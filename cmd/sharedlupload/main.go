// sharedlupload: 文档抽链 / 分享链 → 本地下载 → 伪装 .png 上传
//
// 独立项目（与 139meida 分离）。
//
// 用法:
//   sharedlupload -auth '…' -kdocs 'https://www.kdocs.cn/l/xxx' -dest /_share_import
//   sharedlupload -auth '…' -links links.txt -dest /_share_import
//   sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only -links-out /tmp/links.txt
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wuqu7990/sharedlupload/internal/kdocs"
	"github.com/wuqu7990/sharedlupload/internal/yun139"
	"gopkg.in/yaml.v3"
)

type simpleConfig struct {
	Cloud struct {
		Authorization string `yaml:"authorization"`
		UserDomainID  string `yaml:"user_domain_id"`
	} `yaml:"cloud"`
}

func main() {
	cfgPath := flag.String("config", "", "optional yaml with cloud.authorization")
	authFlag := flag.String("auth", "", "Authorization header value (overrides config)")
	linksFile := flag.String("links", "", "text file of share URLs, one per line")
	oneLink := flag.String("link", "", "single share URL or link id")
	kdocsURL := flag.String("kdocs", "", "kdocs/wps document URL: extract 139 share links then process")
	extractOnly := flag.Bool("extract-only", false, "only extract links from -kdocs (no download/upload); requires no auth")
	linksOut := flag.String("links-out", "", "write extracted/loaded links to this file")
	kdocsWait := flag.Duration("kdocs-wait", 12*time.Second, "settle time after kdocs page load / after TOC clicks")
	kdocsTimeout := flag.Duration("kdocs-timeout", 5*time.Minute, "overall kdocs extract timeout")
	dest := flag.String("dest", "/_share_import", "cloud destination folder path")
	cache := flag.String("cache", "/tmp/sharedlupload_cache", "local download cache dir")
	disguise := flag.String("disguise", ".png", "disguise suffix for video upload (empty to disable)")
	restore := flag.Bool("restore", true, "rename back after disguised upload")
	keepLocal := flag.Bool("keep-local", false, "keep local cache after upload")
	maxFiles := flag.Int("max-files", 0, "stop after N files total (0=unlimited)")
	skipExt := flag.String("skip-ext", ".zip,.rar,.7z,.tar,.gz,.tgz,.bz2,.xz", "comma-separated extensions to skip")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	links, err := collectLinks(*linksFile, *oneLink)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if strings.TrimSpace(*kdocsURL) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), *kdocsTimeout+30*time.Second)
		extracted, err := kdocs.ExtractShareLinks(ctx, *kdocsURL, kdocs.ExtractOptions{
			WaitAfterLoad: *kdocsWait,
			Timeout:       *kdocsTimeout,
			Logger:        log,
		})
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "kdocs extract:", err)
			os.Exit(1)
		}
		log.Info("kdocs extracted", "count", len(extracted), "url", *kdocsURL)
		links = kdocs.MergeUnique(links, extracted...)
	}

	if len(links) == 0 {
		fmt.Fprintln(os.Stderr, "usage: sharedlupload -kdocs <doc-url> | -links file.txt | -link url")
		os.Exit(2)
	}

	if *linksOut != "" {
		if err := writeLinksFile(*linksOut, links); err != nil {
			fmt.Fprintln(os.Stderr, "links-out:", err)
			os.Exit(1)
		}
		log.Info("wrote links", "path", *linksOut, "count", len(links))
	}

	if *extractOnly {
		if *linksOut == "" {
			for _, u := range links {
				fmt.Println(u)
			}
		}
		log.Info("extract-only done", "links", len(links))
		return
	}

	auth := strings.TrimSpace(*authFlag)
	domainID := ""
	if *cfgPath != "" {
		cfg, err := loadConfig(*cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "config:", err)
			os.Exit(1)
		}
		if auth == "" {
			auth = strings.TrimSpace(cfg.Cloud.Authorization)
		}
		domainID = strings.TrimSpace(cfg.Cloud.UserDomainID)
	}
	if auth == "" {
		auth = strings.TrimSpace(os.Getenv("YUN139_AUTHORIZATION"))
	}
	if auth == "" {
		fmt.Fprintln(os.Stderr, "missing authorization: use -auth, -config, or YUN139_AUTHORIZATION (or -extract-only)")
		os.Exit(1)
	}

	opts := []yun139.Option{yun139.WithLogger(log)}
	if domainID != "" {
		opts = append(opts, yun139.WithUserDomainID(domainID))
	}
	cl, err := yun139.NewClient(auth, opts...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "client:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	if err := cl.Init(ctx); err != nil {
		log.Warn("init", "err", err)
	}

	parentID, err := cl.EnsureFolderPath(ctx, *dest)
	if err != nil {
		fmt.Fprintln(os.Stderr, "EnsureFolderPath:", err)
		os.Exit(1)
	}
	log.Info("dest ready", "path", *dest, "id_len", len(parentID))

	skip := parseSkipExt(*skipExt)
	if err := os.MkdirAll(*cache, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var done int
	for i, raw := range links {
		if *maxFiles > 0 && done >= *maxFiles {
			break
		}
		ref, err := resolveLink(ctx, cl, raw)
		if err != nil {
			log.Error("resolve", "i", i, "err", err)
			continue
		}
		log.Info("share", "i", i+1, "n", len(links), "link_len", len(ref.LinkID), "host", ref.HostForm)

		entries, err := cl.ListShare(ctx, ref)
		if err != nil {
			log.Error("list", "err", err)
			continue
		}
		for _, e := range entries {
			if *maxFiles > 0 && done >= *maxFiles {
				break
			}
			if e.IsDir {
				continue
			}
			if shouldSkip(e.Name, skip) {
				log.Info("skip archive", "name", e.Name)
				continue
			}
			safe := sanitizeName(e.Name)
			local := filepath.Join(*cache, ref.LinkID, e.ID+"_"+safe)
			log.Info("download", "name", e.Name, "size", e.Size, "co_len", len(e.ID))

			dlCtx, dlCancel := context.WithTimeout(ctx, 2*time.Hour)
			n, err := cl.DownloadShareFile(dlCtx, ref, e, local)
			dlCancel()
			if err != nil {
				log.Error("download failed", "name", e.Name, "err", err)
				continue
			}
			log.Info("downloaded", "bytes", n, "path", local)

			upCtx, upCancel := context.WithTimeout(ctx, 2*time.Hour)
			res, err := cl.Upload(upCtx, local, yun139.UploadOptions{
				ParentFileID:   parentID,
				DisplayName:    e.Name,
				DisguiseSuffix: *disguise,
				RestoreName:    *restore,
				Progress: func(uploaded, total int64) {
					if total > 0 && uploaded%(200<<20) < (1<<20) {
						log.Info("upload progress", "name", e.Name, "pct", uploaded*100/total)
					}
				},
			})
			upCancel()
			if err != nil {
				log.Error("upload failed", "name", e.Name, "err", err)
				continue
			}
			log.Info("uploaded",
				"name", e.Name,
				"cloud", res.CloudName,
				"file_id_len", len(res.FileID),
				"rapid", res.RapidUploaded,
				"renamed", res.Renamed,
				"size", res.Size,
			)
			done++
			if !*keepLocal {
				_ = os.Remove(local)
			}
		}
	}
	log.Info("done", "files", done)
}

func loadConfig(path string) (*simpleConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg simpleConfig
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func collectLinks(file, one string) ([]string, error) {
	var out []string
	if strings.TrimSpace(one) != "" {
		out = append(out, strings.TrimSpace(one))
	}
	if strings.TrimSpace(file) == "" {
		return out, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out, sc.Err()
}

func writeLinksFile(path string, links []string) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, u := range links {
		if _, err := fmt.Fprintln(w, u); err != nil {
			return err
		}
	}
	return w.Flush()
}

func resolveLink(ctx context.Context, cl *yun139.Client, raw string) (yun139.ShareRef, error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") {
		return cl.ResolveShare(ctx, raw)
	}
	return yun139.ShareRef{LinkID: raw, HostForm: "manual"}, nil
}

func parseSkipExt(s string) map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, ".") {
			p = "." + p
		}
		m[p] = true
	}
	return m
}

func shouldSkip(name string, skip map[string]bool) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return skip[ext]
}

func sanitizeName(name string) string {
	name = filepath.Base(name)
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	name = repl.Replace(name)
	if len(name) > 180 {
		ext := filepath.Ext(name)
		name = name[:180-len(ext)] + ext
	}
	if name == "" || name == "." {
		name = "file.bin"
	}
	return name
}

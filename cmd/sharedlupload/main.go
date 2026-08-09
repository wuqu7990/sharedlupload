// sharedlupload: 文档抽链 / 分享链 → 本地下载 → 伪装 .png 上传
//
// 独立项目（与 139meida 分离）。
//
// 用法:
//   sharedlupload -auth '…' -kdocs 'https://www.kdocs.cn/l/xxx' -dest /_share_import
//   sharedlupload -auth '…' -links links.txt -dest /_share_import -save-folder
//   sharedlupload -auth '…' -link 'https://yun.139.com/shareweb/#/w/i/xxx' -save-folder
//   sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only -links-out /tmp/links.txt
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path"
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
	listOnly := flag.Bool("list-only", false, "only list share files (no download/upload); requires auth")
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
	saveFolder := flag.Bool("save-folder", true, "preserve share folder tree under -dest (simulate 一键转存整夹)")
	tryAPISave := flag.Bool("try-api-save", false, "first try downloadToPersonCloud (often 404); fall back to download+upload")
	shareRootName := flag.Bool("share-root-name", true, "wrap each share under its root folder name or link id")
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

	baseParentID, err := cl.EnsureFolderPath(ctx, *dest)
	if err != nil {
		fmt.Fprintln(os.Stderr, "EnsureFolderPath:", err)
		os.Exit(1)
	}
	log.Info("dest ready", "path", *dest, "id_len", len(baseParentID), "save_folder", *saveFolder)

	if *listOnly {
		for i, raw := range links {
			ref, err := resolveLink(ctx, cl, raw)
			if err != nil {
				log.Error("resolve", "i", i, "err", err)
				continue
			}
			entries, err := cl.ListShare(ctx, ref)
			if err != nil {
				log.Error("list", "err", err)
				continue
			}
			files, dirs := 0, 0
			for _, e := range entries {
				kind := "FILE"
				if e.IsDir {
					kind = "DIR"
					dirs++
				} else {
					files++
				}
				rel := shareEntryRelDir(entries, e)
				fmt.Printf("%s\t%d\t%s\t%s\t%s\n", kind, e.Size, e.ID, rel, e.Name)
			}
			log.Info("list-only", "link", ref.LinkID, "files", files, "dirs", dirs, "all", len(entries))
		}
		return
	}

	skip := parseSkipExt(*skipExt)
	if err := os.MkdirAll(*cache, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// cache of cloud folder path -> id under this run
	folderCache := map[string]string{
		strings.TrimRight(*dest, "/"): baseParentID,
		"":                            baseParentID,
	}

	var done, failed int
	for i, raw := range links {
		if *maxFiles > 0 && done >= *maxFiles {
			break
		}
		ref, err := resolveLink(ctx, cl, raw)
		if err != nil {
			log.Error("resolve", "i", i, "err", err)
			failed++
			continue
		}
		log.Info("share", "i", i+1, "n", len(links), "link_len", len(ref.LinkID), "host", ref.HostForm)

		entries, err := cl.ListShare(ctx, ref)
		if err != nil {
			log.Error("list", "err", err)
			failed++
			continue
		}
		filesN, dirsN := countEntries(entries)
		log.Info("share listed", "files", filesN, "dirs", dirsN, "all", len(entries))

		// Optional: try server-side folder transfer first (usually 404 on current gateway).
		if *tryAPISave {
			tried := tryAPIFolderSave(ctx, cl, ref, entries, baseParentID, log)
			if tried {
				log.Info("try-api-save claimed success; still verifying via download path is recommended")
			}
		}

		// Ensure empty directories exist on cloud when preserving tree.
		wrap := ""
		if *saveFolder && *shareRootName {
			wrap = shareWrapName(entries, ref)
		}

		if *saveFolder {
			for _, e := range entries {
				if !e.IsDir {
					continue
				}
				rel := shareEntryRelDir(entries, e)
				cloudPath := joinCloud(*dest, wrap, rel, e.Name)
				if _, err := ensureCachedFolder(ctx, cl, folderCache, cloudPath); err != nil {
					log.Warn("ensure dir", "path", cloudPath, "err", err)
				}
			}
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

			parentCloudID := baseParentID
			cloudDir := *dest
			if *saveFolder {
				rel := shareEntryRelDir(entries, e)
				cloudDir = joinCloud(*dest, wrap, rel)
				id, err := ensureCachedFolder(ctx, cl, folderCache, cloudDir)
				if err != nil {
					log.Error("ensure parent folder", "path", cloudDir, "err", err)
					failed++
					continue
				}
				parentCloudID = id
			}

			safe := sanitizeName(e.Name)
			local := filepath.Join(*cache, ref.LinkID, e.ID+"_"+safe)
			log.Info("download", "name", e.Name, "size", e.Size, "cloud_dir", cloudDir, "co_len", len(e.ID))

			dlCtx, dlCancel := context.WithTimeout(ctx, 2*time.Hour)
			n, err := cl.DownloadShareFile(dlCtx, ref, e, local)
			dlCancel()
			if err != nil {
				log.Error("download failed", "name", e.Name, "err", err)
				failed++
				continue
			}
			log.Info("downloaded", "bytes", n, "path", local)

			upCtx, upCancel := context.WithTimeout(ctx, 2*time.Hour)
			res, err := cl.Upload(upCtx, local, yun139.UploadOptions{
				ParentFileID:   parentCloudID,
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
				failed++
				continue
			}
			log.Info("uploaded",
				"name", e.Name,
				"cloud", res.CloudName,
				"dir", cloudDir,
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
	log.Info("done", "files", done, "failed", failed, "save_folder", *saveFolder)
}

func tryAPIFolderSave(ctx context.Context, cl *yun139.Client, ref yun139.ShareRef, entries []yun139.ShareEntry, parentID string, log *slog.Logger) bool {
	var rootDirs []string
	for _, e := range entries {
		if e.IsDir && (e.ParentID == "" || e.ParentID == "root") {
			rootDirs = append(rootDirs, e.ID)
		}
	}
	if len(rootDirs) == 0 {
		// no root dir — batch all file coIDs (may be large; try first 20)
		var cos []string
		for _, e := range entries {
			if !e.IsDir {
				cos = append(cos, e.ID)
			}
			if len(cos) >= 20 {
				break
			}
		}
		if len(cos) == 0 {
			return false
		}
		raw, err := cl.SaveShareBatch(ctx, ref, cos, nil, parentID)
		log.Info("try-api-save files", "n", len(cos), "err", errString(err), "raw_len", len(raw))
		return err == nil
	}
	raw, err := cl.SaveShareBatch(ctx, ref, nil, rootDirs, parentID)
	log.Info("try-api-save dirs", "n", len(rootDirs), "err", errString(err), "raw_len", len(raw))
	return err == nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func countEntries(entries []yun139.ShareEntry) (files, dirs int) {
	for _, e := range entries {
		if e.IsDir {
			dirs++
		} else {
			files++
		}
	}
	return
}

// shareWrapName picks an extra top-level folder under -dest only when the share
// has root-level files (flat). If everything already lives under share folders
// (e.g. 九•门/…), return "" so we don't double-nest 九•门/九•门.
func shareWrapName(entries []yun139.ShareEntry, ref yun139.ShareRef) string {
	hasRootFile := false
	for _, e := range entries {
		if !e.IsDir && (e.ParentID == "" || e.ParentID == "root") {
			hasRootFile = true
			break
		}
	}
	if !hasRootFile {
		return ""
	}
	for _, e := range entries {
		if e.IsDir && (e.ParentID == "" || e.ParentID == "root") {
			if n := sanitizeName(e.Name); n != "" {
				return n
			}
		}
	}
	if ref.LinkID != "" {
		return "share_" + ref.LinkID
	}
	return "share"
}

// shareEntryRelDir returns the relative directory path (no filename) of entry
// inside the share, using ParentID chain. Empty means share root.
func shareEntryRelDir(entries []yun139.ShareEntry, e yun139.ShareEntry) string {
	byID := make(map[string]yun139.ShareEntry, len(entries))
	for _, x := range entries {
		byID[x.ID] = x
	}
	var parts []string
	cur := e.ParentID
	seen := map[string]bool{}
	for cur != "" && cur != "root" && !seen[cur] {
		seen[cur] = true
		d, ok := byID[cur]
		if !ok {
			break
		}
		parts = append([]string{sanitizeName(d.Name)}, parts...)
		cur = d.ParentID
	}
	return path.Join(parts...)
}

func joinCloud(parts ...string) string {
	var out []string
	for _, p := range parts {
		p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
		p = strings.Trim(p, "/")
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return "/"
	}
	return "/" + strings.Join(out, "/")
}

func ensureCachedFolder(ctx context.Context, cl *yun139.Client, cache map[string]string, cloudPath string) (string, error) {
	cloudPath = strings.ReplaceAll(strings.TrimSpace(cloudPath), "\\", "/")
	if cloudPath == "" {
		cloudPath = "/"
	}
	if !strings.HasPrefix(cloudPath, "/") {
		cloudPath = "/" + cloudPath
	}
	// normalize trailing slash
	if cloudPath != "/" {
		cloudPath = strings.TrimRight(cloudPath, "/")
	}
	if id, ok := cache[cloudPath]; ok {
		return id, nil
	}
	id, err := cl.EnsureFolderPath(ctx, cloudPath)
	if err != nil {
		return "", err
	}
	cache[cloudPath] = id
	return id, nil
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

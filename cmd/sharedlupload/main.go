// sharedlupload: 文档抽链 / 分享链 → 官方转存 或 洗码上传
//
// 独立项目（与 139meida 分离）。
//
// 用法:
//   # 官方整夹转存（默认）+ 转存后删图/压缩包、iso→mkv
//   sharedlupload -auth '…' -link 'https://yun.139.com/shareweb/#/w/i/xxx' -dest /_share_import
//
//   # 洗码：本地下载 → 伪装上传（跳过图片/压缩包；iso 以 .mkv 名上传）
//   sharedlupload -auth '…' -link '…' -dest /_share_import -wash
//
//   sharedlupload -kdocs '…' -extract-only -links-out /tmp/links.txt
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
	listOnly := flag.Bool("list-only", false, "only list share files (no transfer); requires auth")
	linksOut := flag.String("links-out", "", "write extracted/loaded links to this file")
	kdocsWait := flag.Duration("kdocs-wait", 12*time.Second, "settle time after kdocs page load / after TOC clicks")
	kdocsTimeout := flag.Duration("kdocs-timeout", 5*time.Minute, "overall kdocs extract timeout")
	dest := flag.String("dest", "/_share_import", "cloud destination folder path")
	cache := flag.String("cache", "/tmp/sharedlupload_cache", "local download cache dir (wash mode)")
	disguise := flag.String("disguise", ".png", "disguise suffix for wash-mode upload (empty to disable)")
	restore := flag.Bool("restore", true, "rename back after disguised upload (wash mode)")
	keepLocal := flag.Bool("keep-local", false, "keep local cache after upload (wash mode)")
	maxFiles := flag.Int("max-files", 0, "stop after N files total in wash mode (0=unlimited)")
	skipExt := flag.String("skip-ext", "", "extra comma-separated extensions to skip in wash mode")

	// Transfer mode
	wash := flag.Bool("wash", false, "洗码模式：本地下载→伪装上传（关闭则走官方 createOuterLinkBatchOprTask 转存）")
	// also accept Chinese alias via env SHARDLUPLOAD_WASH=1 if needed — flag is primary
	saveFolder := flag.Bool("save-folder", true, "wash mode: preserve share folder tree under -dest")
	shareRootName := flag.Bool("share-root-name", true, "wash mode: wrap flat shares under a root name")

	// Post-process after transfer (both modes)
	postProcess := flag.Bool("post-process", true, "after transfer: delete images/archives, rename .iso→.mkv")
	deleteImages := flag.Bool("delete-images", true, "post-process: delete image files")
	deleteArchives := flag.Bool("delete-archives", true, "post-process: delete archive files")
	isoToMKV := flag.Bool("iso-to-mkv", true, "post-process / wash: treat .iso as .mkv name")
	waitVisible := flag.Duration("wait-visible", 30*time.Second, "after API save, wait for items to appear before post-process")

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
		fmt.Fprintln(os.Stderr, "usage: sharedlupload -kdocs <doc-url> | -links file.txt | -link url  [-wash]")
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
	log.Info("dest ready", "path", *dest, "id_len", len(baseParentID), "wash", *wash, "post_process", *postProcess)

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

	ppOpt := yun139.PostProcessOptions{
		DeleteImages:   *deleteImages,
		DeleteArchives: *deleteArchives,
		ISOToMKV:       *isoToMKV,
	}

	var done, failed int
	if *wash {
		done, failed = runWashMode(ctx, cl, links, *dest, baseParentID, *cache, *disguise, *restore, *keepLocal, *maxFiles, *skipExt, *saveFolder, *shareRootName, *isoToMKV, ppOpt, *postProcess, log)
	} else {
		done, failed = runAPISaveMode(ctx, cl, links, baseParentID, *waitVisible, ppOpt, *postProcess, log)
	}
	log.Info("done", "ok_shares_or_files", done, "failed", failed, "wash", *wash)
}

func runAPISaveMode(
	ctx context.Context,
	cl *yun139.Client,
	links []string,
	baseParentID string,
	waitVisible time.Duration,
	ppOpt yun139.PostProcessOptions,
	doPost bool,
	log *slog.Logger,
) (done, failed int) {
	for i, raw := range links {
		ref, err := resolveLink(ctx, cl, raw)
		if err != nil {
			log.Error("resolve", "i", i, "err", err)
			failed++
			continue
		}
		log.Info("share", "i", i+1, "n", len(links), "link", ref.LinkID, "mode", "api-save")

		entries, err := cl.ListShare(ctx, ref)
		if err != nil {
			log.Error("list", "err", err)
			failed++
			continue
		}
		filesN, dirsN := countEntries(entries)
		log.Info("share listed", "files", filesN, "dirs", dirsN, "all", len(entries))

		// Snapshot target folder before save (to know new children)
		before, _ := cl.List(ctx, baseParentID)
		beforeIDs := map[string]bool{}
		for _, it := range before {
			beforeIDs[it.FileID] = true
		}

		res, err := cl.SaveShareTreeAPI(ctx, ref, entries, baseParentID)
		if err != nil {
			log.Error("api-save failed", "err", err)
			failed++
			continue
		}
		log.Info("api-save ok", "task_id", res.TaskID, "task_len", len(res.TaskID))
		done++

		// Wait for root items, then wait for tree content to fill (async transfer).
		n, _ := cl.WaitShareVisible(ctx, baseParentID, len(before)+1, waitVisible)
		log.Info("visible check", "items_in_dest", n, "before", len(before))

		if !doPost {
			continue
		}
		// Post-process only newly appeared top-level items (and their trees)
		after, err := cl.List(ctx, baseParentID)
		if err != nil {
			log.Warn("post list", "err", err)
			continue
		}
		for _, it := range after {
			if beforeIDs[it.FileID] {
				continue
			}
			if it.IsFolder() {
				// Transfer is async: wait until tree file count stabilizes.
				// minFiles: at least 1 if share had files; prefer a soft target.
				minFiles := 1
				if filesN >= 5 {
					minFiles = 5 // enough to catch jpg + some isos for post-process
				} else if filesN > 0 {
					minFiles = filesN
				}
				stableFor := 8 * time.Second
				treeN, _ := cl.WaitTreeStable(ctx, it.FileID, minFiles, stableFor, waitVisible)
				log.Info("folder tree wait", "name", it.Name, "tree_files", treeN, "min", minFiles)
			}
			st, err := cl.PostProcessCloudTree(ctx, it.FileID, ppOpt)
			if err != nil {
				if !it.IsFolder() {
					st2, err2 := postProcessSingle(ctx, cl, it, ppOpt)
					if err2 != nil {
						log.Warn("post-process", "name", it.Name, "err", err, "single_err", err2)
					} else {
						log.Info("post-process file", "name", it.Name, "deleted", st2.Deleted, "renamed", st2.Renamed)
					}
					continue
				}
				log.Warn("post-process", "name", it.Name, "err", err)
				continue
			}
			log.Info("post-process", "name", it.Name, "walked", st.Walked, "deleted", st.Deleted, "renamed", st.Renamed)
			// If tree still empty (slow transfer), schedule one more delayed pass.
			if it.IsFolder() && st.Walked == 0 {
				log.Info("post-process retry wait", "name", it.Name, "extra", waitVisible.String())
				select {
				case <-ctx.Done():
				case <-time.After(waitVisible):
				}
				st2, err2 := cl.PostProcessCloudTree(ctx, it.FileID, ppOpt)
				if err2 != nil {
					log.Warn("post-process retry", "name", it.Name, "err", err2)
				} else {
					log.Info("post-process retry", "name", it.Name, "walked", st2.Walked, "deleted", st2.Deleted, "renamed", st2.Renamed)
				}
			}
		}
		// Also process any new root-level files
		for _, it := range after {
			if beforeIDs[it.FileID] || it.IsFolder() {
				continue
			}
			st, err := postProcessSingle(ctx, cl, it, ppOpt)
			if err != nil {
				log.Warn("post-process file", "name", it.Name, "err", err)
				continue
			}
			if st.Deleted > 0 || st.Renamed > 0 {
				log.Info("post-process file", "name", it.Name, "deleted", st.Deleted, "renamed", st.Renamed)
			}
		}
	}
	return done, failed
}

func postProcessSingle(ctx context.Context, cl *yun139.Client, it yun139.FileItem, opt yun139.PostProcessOptions) (yun139.PostProcessStats, error) {
	var st yun139.PostProcessStats
	st.Walked = 1
	ext := strings.ToLower(path.Ext(it.Name))
	if opt.DeleteImages && yun139.IsImageName(it.Name) {
		if err := cl.Delete(ctx, it.FileID); err != nil {
			return st, err
		}
		st.Deleted = 1
		return st, nil
	}
	if opt.DeleteArchives && yun139.IsArchiveName(it.Name) {
		if err := cl.Delete(ctx, it.FileID); err != nil {
			return st, err
		}
		st.Deleted = 1
		return st, nil
	}
	if opt.ISOToMKV && ext == ".iso" {
		newName := it.Name[:len(it.Name)-len(path.Ext(it.Name))] + ".mkv"
		if err := cl.Rename(ctx, it.FileID, newName); err != nil {
			return st, err
		}
		st.Renamed = 1
	}
	return st, nil
}

func runWashMode(
	ctx context.Context,
	cl *yun139.Client,
	links []string,
	dest string,
	baseParentID string,
	cache string,
	disguise string,
	restore, keepLocal bool,
	maxFiles int,
	skipExt string,
	saveFolder, shareRootName, isoToMKV bool,
	ppOpt yun139.PostProcessOptions,
	doPost bool,
	log *slog.Logger,
) (done, failed int) {
	skip := parseSkipExt(skipExt)
	// always skip images/archives in wash mode (user: 不保存，直接删除 = 不下载)
	for ext := range map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true, ".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true} {
		skip[ext] = true
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		log.Error("cache", "err", err)
		return 0, 1
	}
	folderCache := map[string]string{
		strings.TrimRight(dest, "/"): baseParentID,
		"":                          baseParentID,
	}

	var touchedRoots []string // cloud paths created for post-process

	for i, raw := range links {
		if maxFiles > 0 && done >= maxFiles {
			break
		}
		ref, err := resolveLink(ctx, cl, raw)
		if err != nil {
			log.Error("resolve", "i", i, "err", err)
			failed++
			continue
		}
		log.Info("share", "i", i+1, "n", len(links), "link", ref.LinkID, "mode", "wash")

		entries, err := cl.ListShare(ctx, ref)
		if err != nil {
			log.Error("list", "err", err)
			failed++
			continue
		}
		filesN, dirsN := countEntries(entries)
		log.Info("share listed", "files", filesN, "dirs", dirsN)

		wrap := ""
		if saveFolder && shareRootName {
			wrap = shareWrapName(entries, ref)
		}
		if saveFolder {
			for _, e := range entries {
				if !e.IsDir {
					continue
				}
				rel := shareEntryRelDir(entries, e)
				cloudPath := joinCloud(dest, wrap, rel, e.Name)
				if id, err := ensureCachedFolder(ctx, cl, folderCache, cloudPath); err != nil {
					log.Warn("ensure dir", "path", cloudPath, "err", err)
				} else if wrap != "" || rel != "" || e.Name != "" {
					_ = id
					touchedRoots = appendUnique(touchedRoots, joinCloud(dest, wrap))
				}
			}
		}
		rootTouch := joinCloud(dest, wrap)
		if rootTouch == "" || rootTouch == "/" {
			rootTouch = dest
		}
		touchedRoots = appendUnique(touchedRoots, rootTouch)

		for _, e := range entries {
			if maxFiles > 0 && done >= maxFiles {
				break
			}
			if e.IsDir {
				continue
			}
			if shouldSkip(e.Name, skip) || yun139.IsImageName(e.Name) || yun139.IsArchiveName(e.Name) {
				log.Info("skip (image/archive/ext)", "name", e.Name)
				continue
			}

			parentCloudID := baseParentID
			cloudDir := dest
			if saveFolder {
				rel := shareEntryRelDir(entries, e)
				cloudDir = joinCloud(dest, wrap, rel)
				id, err := ensureCachedFolder(ctx, cl, folderCache, cloudDir)
				if err != nil {
					log.Error("ensure parent folder", "path", cloudDir, "err", err)
					failed++
					continue
				}
				parentCloudID = id
			}

			displayName := yun139.DisplayNameAfterRules(e.Name, isoToMKV)
			safe := sanitizeName(e.Name)
			local := filepath.Join(cache, ref.LinkID, e.ID+"_"+safe)
			log.Info("download", "name", e.Name, "as", displayName, "size", e.Size, "cloud_dir", cloudDir)

			dlCtx, dlCancel := context.WithTimeout(ctx, 2*time.Hour)
			n, err := cl.DownloadShareFile(dlCtx, ref, e, local)
			dlCancel()
			if err != nil {
				log.Error("download failed", "name", e.Name, "err", err)
				failed++
				continue
			}
			log.Info("downloaded", "bytes", n)

			upCtx, upCancel := context.WithTimeout(ctx, 2*time.Hour)
			res, err := cl.Upload(upCtx, local, yun139.UploadOptions{
				ParentFileID:   parentCloudID,
				DisplayName:    displayName,
				DisguiseSuffix: disguise,
				RestoreName:    restore,
				Progress: func(uploaded, total int64) {
					if total > 0 && uploaded%(200<<20) < (1<<20) {
						log.Info("upload progress", "name", displayName, "pct", uploaded*100/total)
					}
				},
			})
			upCancel()
			if err != nil {
				log.Error("upload failed", "name", displayName, "err", err)
				failed++
				continue
			}
			log.Info("uploaded",
				"name", displayName,
				"cloud", res.CloudName,
				"dir", cloudDir,
				"rapid", res.RapidUploaded,
				"size", res.Size,
			)
			done++
			if !keepLocal {
				_ = os.Remove(local)
			}
		}
	}

	if doPost {
		for _, p := range touchedRoots {
			id, err := ensureCachedFolder(ctx, cl, folderCache, p)
			if err != nil {
				// try list by EnsureFolderPath
				id, err = cl.EnsureFolderPath(ctx, p)
				if err != nil {
					log.Warn("post ensure", "path", p, "err", err)
					continue
				}
			}
			st, err := cl.PostProcessCloudTree(ctx, id, ppOpt)
			if err != nil {
				log.Warn("post-process", "path", p, "err", err)
				continue
			}
			log.Info("post-process", "path", p, "walked", st.Walked, "deleted", st.Deleted, "renamed", st.Renamed)
		}
	}
	return done, failed
}

func appendUnique(ss []string, s string) []string {
	s = strings.TrimRight(s, "/")
	if s == "" {
		s = "/"
	}
	for _, x := range ss {
		if x == s {
			return ss
		}
	}
	return append(ss, s)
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

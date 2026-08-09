# sharedlupload

独立工具（**与 [139meida](https://github.com/wuqu7990/139meida) 分离**）：

1. **（可选）从 kdocs/wps 文档抽 移动云盘分享链**（Chrome 无头 + 网络体/UTF-16LE 扫描）
2. **分享直下** `dlFromOutLinkV3`
3. **伪装 `.png` 上传**到个人云

## 依赖

- Go 1.22+
- 本机 Chrome/Chromium（文档抽链需要；可用 `CHROME_BIN` 指定）
- 移动云盘 `Authorization`（下载/上传需要；纯抽链可用 `-extract-only`）

## 构建

```bash
go build -o sharedlupload ./cmd/sharedlupload
```

## 用法

### 一键：文档 → 抽链 → 下载 → 伪装上传

```bash
./sharedlupload \
  -auth '…' \
  -kdocs 'https://www.kdocs.cn/l/xxx' \
  -dest /_share_import \
  -disguise .png \
  -restore \
  -links-out /tmp/extracted_links.txt
```

### 只抽链（不上传）

```bash
./sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only -links-out /tmp/links.txt
# 或打印到 stdout
./sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only
```

### 已有链接列表

```bash
./sharedlupload -auth '…' -links links.txt -dest /_share_import
./sharedlupload -auth '…' -link 'https://caiyun.139.com/m/i?xxx'
```

## 主要参数

| 参数 | 说明 |
|------|------|
| `-kdocs` | kdocs/wps 文档 URL，自动抽 139 分享链 |
| `-extract-only` | 只抽链，不下载/上传（无需 auth） |
| `-links-out` | 把链接写到文件 |
| `-kdocs-wait` | 页面加载后等待 XHR（默认 8s） |
| `-kdocs-timeout` | 抽链总超时（默认 90s） |
| `-links` / `-link` | 已有分享链接 |
| `-auth` / `-config` / `YUN139_AUTHORIZATION` | 账号授权 |
| `-dest` | 云端目录（默认 `/_share_import`） |
| `-disguise` | 伪装后缀（默认 `.png`） |
| `-restore` | 上传后改回真名 |
| `-max-files` | 最多处理文件数 |

环境变量：`YUN139_AUTHORIZATION`、`CHROME_BIN`、`CHROME_NO_SANDBOX`

## 抽链原理（简版）

- headless Chrome 打开文档
- 监听 Network，拉取 kdocs/weboffice/ksheet 响应体
- UTF-8 + **UTF-16LE** 扫描 `caiyun.139.com` / `yun.139.com` 分享 URL
- 去重后进入下载/上传流水线

> 复杂卡片元数据/日更调度仍在 139meida `docimport`；本工具聚焦「链接清单 → 入库上传」。

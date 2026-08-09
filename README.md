# sharedlupload

独立工具（**与 [139meida](https://github.com/wuqu7990/139meida) 分离**）：

1. **（可选）从 kdocs/wps 文档抽 移动云盘分享链**（Chrome 无头 + OTL/`APP._otl_data_` + workbook 扫描）
2. **分享列举**（分页 + 递归目录，拉全量）
3. **整夹模拟转存**（`-save-folder`）：在个人云重建目录树 → `dlFromOutLinkV3` 直下 → 伪装上传
4. **（可选）尝试官方 `downloadToPersonCloud`**（`-try-api-save`，当前网关常 404，失败自动回退直下上传）

## 依赖

- Go 1.22+
- 本机 Chrome/Chromium（文档抽链需要；可用 `CHROME_BIN` 指定）
- 移动云盘 `Authorization`（下载/上传需要；纯抽链可用 `-extract-only`）

## 构建

```bash
go build -o sharedlupload ./cmd/sharedlupload
```

## 用法

### 整夹模拟转存（推荐，默认开启）

```bash
./sharedlupload \
  -auth '…' \
  -link 'https://yun.139.com/shareweb/#/w/i/2wFGs0hpYZAvy' \
  -dest /_share_import \
  -save-folder \
  -disguise .png \
  -restore
```

效果示例（个人云）：

```text
/_share_import/
  九•门（2026）/
    普码/
      01.iso
      …
    01-4K.高码率.iso
    …
    ISO•播放器推荐.jpg
```

### 只列举（不下载）

```bash
./sharedlupload -auth '…' -link 'https://yun.139.com/shareweb/#/w/i/xxx' -list-only
```

### 文档 → 抽链 → 整夹上传

```bash
./sharedlupload \
  -auth '…' \
  -kdocs 'https://www.kdocs.cn/l/xxx' \
  -dest /_share_import \
  -save-folder \
  -links-out /tmp/extracted_links.txt
```

### 只抽链

```bash
./sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only -links-out /tmp/links.txt
```

### 可选：先试官方转存 API

```bash
./sharedlupload -auth '…' -link '…' -dest /_share_import -save-folder -try-api-save
```

> 实测 `downloadToPersonCloud` 在 `share-kd-njs` 常返回 HTTP 404（单文件/整目录都一样）。  
> 失败后仍走直下+上传，不中断。

## 主要参数

| 参数 | 说明 |
|------|------|
| `-save-folder` | **默认 true**：保留分享内目录结构（模拟一键转存整夹） |
| `-share-root-name` | 默认 true：每个分享包一层根目录名 |
| `-try-api-save` | 先试官方转存 API，失败回退直下上传 |
| `-list-only` | 只列分享文件/目录 |
| `-kdocs` | kdocs/wps 文档 URL |
| `-extract-only` | 只抽链 |
| `-links` / `-link` | 已有分享链接 |
| `-auth` / `-config` / `YUN139_AUTHORIZATION` | 账号授权 |
| `-dest` | 云端根目录（默认 `/_share_import`） |
| `-disguise` | 伪装后缀（默认 `.png`） |
| `-restore` | 上传后改回真名 |
| `-max-files` | 最多处理文件数 |
| `-skip-ext` | 跳过压缩包扩展名 |

环境变量：`YUN139_AUTHORIZATION`、`CHROME_BIN`、`CHROME_NO_SANDBOX`

## 关于官方「整目录转存」

协议字段：

- `coIDLst`：文件列表（可批量）
- `caIDLst`：目录列表（可整夹）

App「一键转存」走这套；但当前公开网关路径常 404。  
本工具用 **列举 + 建目录 + 直下 + 上传** 达到同等整夹效果。

## 抽链原理（简版）

- OTL 文档：`APP._otl_data_` 全量 JSON
- ksheet：`APP.workbook` 单元格/超链接
- 辅以 Network 体 + UTF-16LE 扫描

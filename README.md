# sharedlupload

独立工具（**与 [139meida](https://github.com/wuqu7990/139meida) 分离**）：

**139 分享链接 → 本地下载 → 伪装 `.png` 上传到个人云**

复用移动云盘 personal API + `dlFromOutLinkV3` 直下 + 相册通道伪装上传。

## 构建

```bash
go build -o sharedlupload ./cmd/sharedlupload
```

## 用法

```bash
# 环境变量或配置文件提供 authorization
export YUN139_AUTHORIZATION='…'

# 链接列表
./sharedlupload -links links.txt -dest /_share_import -disguise .png -restore

# 单条
./sharedlupload -auth '…' -link 'https://caiyun.139.com/m/i?xxx'

# yaml 配置（仅 cloud.authorization）
./sharedlupload -config config.yaml -links links.txt
```

## 参数

| 参数 | 默认 | 说明 |
|------|------|------|
| `-auth` | | Authorization（优先） |
| `-config` | | yaml，读 `cloud.authorization` |
| `-links` | | 每行一条分享 URL |
| `-link` | | 单条 URL / link id |
| `-dest` | `/_share_import` | 云端目标目录 |
| `-cache` | `/tmp/sharedlupload_cache` | 本地下载目录 |
| `-disguise` | `.png` | 伪装后缀；空字符串关闭 |
| `-restore` | true | 上传后改回真名 |
| `-keep-local` | false | 上传后保留本地文件 |
| `-max-files` | 0 | 最多处理 N 个文件 |
| `-skip-ext` | 压缩包扩展名 | 跳过压缩包 |

环境变量：`YUN139_AUTHORIZATION`

## 流程

1. `ListShare` 列分享  
2. `DownloadShareFile`（`dlFromOutLinkV3`）下到本地  
3. `Upload` + `DisguiseSuffix=.png`  
4. 可选改回原名  

## 许可

代码自 139meida 的 `yun139` 客户端抽取用于本独立 CLI；按原项目约定使用。

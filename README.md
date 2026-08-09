# sharedlupload

独立工具（**与 [139meida](https://github.com/wuqu7990/139meida) 分离**）：

1. **（可选）kdocs 抽链**（OTL / workbook）
2. **官方整夹转存**（默认）：`createOuterLinkBatchOprTask`（同 [cloudpan-auto-save](https://github.com/azheng0108/cloudpan-auto-save)）
3. **洗码模式**（`-wash`）：本地下载 → 伪装 `.png` 上传
4. **转存后处理**（默认开）：删图片/压缩包，`.iso` → `.mkv`

## 构建

```bash
go build -o sharedlupload ./cmd/sharedlupload
```

## 用法

### 官方转存（默认，推荐）

```bash
./sharedlupload \
  -auth '…' \
  -link 'https://yun.139.com/shareweb/#/w/i/2wFGs0hpYZAvy' \
  -dest /预处理/待整理
```

服务端整夹转存后自动：

- 删除图片（jpg/png/…）
- 删除压缩包（zip/rar/7z/…）
- 将 `*.iso` 重命名为 `*.mkv`

### 洗码模式

```bash
./sharedlupload \
  -auth '…' \
  -link '…' \
  -dest /预处理/待整理 \
  -wash \
  -disguise .png \
  -restore
```

洗码时：

- **不下载**图片/压缩包（等同不保存）
- `.iso` 以 `.mkv` 显示名上传
- 仍可 `-post-process` 再扫一遍云端

### 只列举

```bash
./sharedlupload -auth '…' -link '…' -list-only
```

### 文档抽链

```bash
./sharedlupload -kdocs 'https://www.kdocs.cn/l/xxx' -extract-only -links-out /tmp/links.txt
```

## 主要参数

| 参数 | 默认 | 说明 |
|------|------|------|
| `-wash` | false | **洗码开关**：开=本地下载伪装上传；关=官方 API 转存 |
| `-post-process` | true | 转存后删图/压缩包、iso→mkv |
| `-delete-images` | true | 删图片 |
| `-delete-archives` | true | 删压缩包 |
| `-iso-to-mkv` | true | iso 改 mkv |
| `-wait-visible` | 30s | API 转存后等待出现再后处理 |
| `-dest` | `/_share_import` | 个人云目标目录 |
| `-disguise` | `.png` | 洗码伪装后缀 |
| `-save-folder` | true | 洗码时保留目录树 |
| `-list-only` | false | 只列分享 |
| `-extract-only` | false | 只抽链 |

环境变量：`YUN139_AUTHORIZATION`、`CHROME_BIN`

## 官方转存接口

```text
POST share-kd-njs.yun.139.com
  /yun-share/richlifeApp/devapp/IBatchOprTask/createOuterLinkBatchOprTask
```

- `catalogInfoList`：整目录 path（`父ID/目录ID` 或根级目录 ID）
- `contentInfoList`：文件 path
- `newCatalogID`：个人云目标目录 ID
- 明文 JSON + Basic Authorization（无需 AES）

> 旧接口 `downloadToPersonCloud` 在当前网关常 404，已弃用为主路径。

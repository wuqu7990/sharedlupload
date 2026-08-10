# 139media · Cottagecore (Vite)

基于 k3 **`03-cottagecore`** 视觉语言重写的 **纯前端** 139media UI，并用同一风格做了 **上传工具** Web 页。

## 页面

| 路径 | 说明 |
|------|------|
| `/` | 云媒体主站：仪表盘 / 媒体库 / 相册 / 本地播种上传 / 云盘 / 设置 |
| `/upload.html` | 上传工具：官方整夹转存、list-only、kdocs 抽链、洗码、历史、设置 |

> 上传工具当前为 **交互模拟**，流程对齐 [sharedlupload](https://github.com/wuqu7990/sharedlupload)，便于后续接真实 CLI/API。

## 风格源

- 模板：`/root/139media-ui-styles-k3/03-cottagecore.html`
- Token：亚麻底、纸色卡片、苔藓主色、Noto Serif SC、虚线分割、不对称圆角

## 开发

```bash
cd /root/projects/139media-cottagecore
npm install
npm run dev
# http://<host>:13400/
# http://<host>:13400/upload.html
```

## 构建预览

```bash
npm run build
npm run preview
```

## 结构

```
src/
  styles/cottagecore.css   # 设计 token + 组件
  lib/shell.ts             # 侧栏 / 多视图 / 队列模拟
  main.ts                  # 主站逻辑
  upload.ts                # 上传工具逻辑
index.html
upload.html
vite.config.ts             # 多页入口
```

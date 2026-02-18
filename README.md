# DupScan

DupScan 是一款高效、轻量级的本地文件重复扫描与管理工具。它可以帮助你快速发现并清理硬盘中的重复文件，支持深度去重（忽略图片 EXIF 信息），并提供友好的 Web 界面进行预览和操作。

![License](https://img.shields.io/github/license/le0lu0/dupscan)
![Go Version](https://img.shields.io/github/go-mod/go-version/le0lu0/dupscan)

## ✨ 特性

- **⚡️ 高效扫描**：基于文件大小和 MD5 哈希的双重验证，快速定位重复文件。
- **🖼️ 深度去重 (Deep Scan)**：支持忽略 JPG/PNG 图片的 EXIF 信息进行查重，即使拍摄时间不同，只要画面一致即可识别。
- **🔒 安全清理**：清理操作并非直接删除，而是将文件移动到 `.removed` 目录，防止误删，安全无忧。
- **🌐 Web 界面**：内置现代化的 React 前端，支持文件预览（图片、视频）、一键选择和批量操作。
- **🐳 Docker 支持**：提供 Docker 镜像，支持 `linux/amd64` 和 `linux/arm64`，一键部署。
- **💻 跨平台**：支持 macOS, Linux, Windows。

## 🚀 快速开始 (Docker)

最简单的使用方式是通过 Docker 部署。

1. **下载 docker-compose.yml**
   ```bash
   curl -O https://raw.githubusercontent.com/le0lu0/dupscan/main/docker-compose.yml
   ```

2. **配置扫描目录**
   修改 `docker-compose.yml` 或通过环境变量启动：
   ```bash
   # 将 /Users/yourname/Photos 挂载到容器内进行扫描
   export SCAN_DIR="/Users/yourname/Photos"
   docker-compose up -d
   ```

3. **访问 Web 界面**
   打开浏览器访问 `http://localhost:8080`。
   默认账号密码会在首次启动时自动创建（或无需认证，视配置而定）。

## 🛠️ 本地构建与运行

如果你想在本地直接运行或开发：

### 前置要求
- Go 1.21+
- Node.js 18+ (用于构建前端)

### 构建步骤

我们提供了一个便捷的 `build.sh` 脚本：

```bash
# 1. 克隆仓库
git clone https://github.com/le0lu0/dupscan.git
cd dupscan

# 2. 构建前端和后端
./build.sh all

# 3. 运行
./dupscan
```

### 仅构建 Docker 镜像

```bash
# 需要安装 docker buildx
./build.sh image
```

## 📖 使用说明

1. **添加文件夹**：在 "Folders" 页面添加你需要扫描的目录。
2. **开始扫描**：点击 "Scan" 按钮，系统会遍历目录并建立索引。
3. **查找重复**：
   - **Quick Find**: 传统的基于文件内容（MD5）完全一致的查重。
   - **Deep Find**: 针对 JPG/PNG 图片，会忽略 EXIF 信息（如拍摄时间、GPS）进行查重。
4. **清理文件**：
   - 在结果列表中勾选要删除的副本。
   - 点击 "Review Selection" 确认。
   - 确认后文件会被移动到对应根目录下的 `.removed` 文件夹中。

## 🛡️ 安全机制

- **软删除**：DupScan **从不直接物理删除文件**。所有被“删除”的文件实际上是被移动到了 `.removed` 隐藏目录中，你可以随时手动恢复。
- **只读扫描**：扫描过程完全只读，Deep Scan 的去 EXIF 操作仅在内存中进行，不会修改原始文件。

## 📝 TODO

- [ ] 支持更多格式的深度去重 (HEIC, 视频等)
- [ ] 增加更多筛选和排序选项
- [ ] 支持多用户管理

## 🤝 贡献

欢迎提交 Issue 和 Pull Request！

## 📄 许可证

MIT License

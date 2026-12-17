# QReNamer

飞牛 fnOS 批量重命名工作台 —— 在 NAS 上对文件批量重命名，对标桌面端 renamer 交互。

![Platform](https://img.shields.io/badge/platform-fnOS-blue)
![Go](https://img.shields.io/badge/Go-1.24-00ADD8)
![Vue](https://img.shields.io/badge/Vue-3.5-4FC08D)
![License](https://img.shields.io/badge/license-MIT-green)

## 功能

- **规则链**：替换、删除、插入、序号、大小写、转码、元数据等多种规则，按顺序执行
- **实时预览**：添加/修改规则后自动预览重命名结果
- **冲突检测**：重名文件自动标红警告
- **预设保存**：常用规则链可保存复用
- **文件夹浏览**：内置路径输入 + 目录浏览，支持快速访问列表
- **深色控制台风格**：近黑底 + 琥珀色主操作色

## 技术栈

| 层 | 技术 |
|----|------|
| 后端 | Go 1.24，单二进制，unix socket 模式 |
| 前端 | Vue 3 + Vite，内嵌到 Go 二进制 |
| 打包 | fnpack（fnOS 官方打包工具 + 开发者证书签名） |

## 目录结构

```
QReNamer/
├── server/           # Go 后端
│   ├── main.go       # 入口，http server + unix socket
│   ├── internal/
│   │   ├── api/      # HTTP handlers
│   │   ├── engine/   # 重命名规则引擎
│   │   └── store/    # 预设/数据持久化
│   └── web/dist/     # 前端构建产物（embed）
├── web/              # Vue 3 前端源码
├── build-fpk/        # fnOS 打包目录
│   ├── manifest      # 应用清单
│   ├── cmd/          # 生命周期脚本
│   ├── config/       # 权限/资源配置
│   └── wizard/       # 应用设置向导
└── .tools/           # 本地开发辅助脚本
```

## 构建

### 前端

```bash
cd web
npm install
npm run build
```

### 后端（Linux amd64）

```bash
cd server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o qrenamer .
```

### 打包 fpk

```bash
fnpack build -d build-fpk --key ./developer.key --cert ./developer.crt
```

## 安装

1. 在 fnOS **应用中心 → 手动安装** 选择 `qrenamer.fpk`
2. 安装后在 **系统设置 → 应用设置 → QReNamer → 可访问文件** 中授权需要操作的文件夹
3. 打开应用，在浏览弹窗输入授权路径即可开始重命名

## 许可证

[MIT](LICENSE) © MisiteQ

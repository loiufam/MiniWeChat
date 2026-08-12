# MiniWeChat

小型微信桌面应用，支持 PC 端登录，包含用户、通讯（单聊）、群聊、消息四大核心模块。

## 技术栈速览

- **PC 客户端**：Electron + Vue 3 + TypeScript + Pinia + Element Plus
- **服务端**：Go + Gin + GORM + gorilla/websocket（原生 WebSocket + 自定义信封协议）
- **存储**：MySQL 8 + Redis 7 + MinIO
- **工程化**：pnpm Workspace（前端）+ Go Module（服务端）+ Docker Compose

## 文档索引

| 文档                                                   | 内容                                                    |
| ------------------------------------------------------ | ------------------------------------------------------- |
| [docs/01-技术选型.md](docs/01-技术选型.md)             | 技术栈决策、版本基线、风险权衡                          |
| [docs/02-架构设计.md](docs/02-架构设计.md)             | 总体架构、模块职责、核心流程（登录/单聊/群聊/离线消息） |
| [docs/03-数据库设计.md](docs/03-数据库设计.md)         | ER 关系、MySQL DDL、Redis Key 设计                      |
| [docs/04-接口与协议设计.md](docs/04-接口与协议设计.md) | REST API 清单、WebSocket 事件协议、错误码               |
| [docs/05-开发计划.md](docs/05-开发计划.md)             | 里程碑（M0~M5）、任务拆解、工程规范                     |

## 目录结构

```
apps/client      Electron PC 客户端（Vue3 渲染层）
server/          Go 服务端（Gin + WS 网关，独立 Go module）
packages/shared  前端侧共享协议与类型（TS）
docs/            设计文档
docker-compose.yml
```

## 快速开始

```bash
# 1. 启动基础设施（MySQL / Redis / MinIO）
docker compose up -d

# 2. 启动服务端（自动执行 GORM AutoMigrate 建表）
cd server && go run ./cmd/server

# 3. 启动 PC 客户端（Electron + Vite HMR）
npx pnpm@9 install
npx pnpm@9 dev:client
```

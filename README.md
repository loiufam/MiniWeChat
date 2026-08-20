# MiniWeChat

从零设计并实现的桌面端即时通讯系统，覆盖用户体系、好友关系、单聊、群聊、消息增强四大核心模块。

技术重心在**长连接网关**与**消息可靠性**：自定义 WebSocket 信封协议、每连接双 goroutine 读写模型、会话内单调递增 seq 保序、幂等去重与离线增量同步。

> 📌 **项目定位**：功能完整的个人项目，非生产系统。**核心并发场景（群红包争抢）已有真实压测数据**：近 3000 并发零超发、金额 100% 守恒，并通过对照实验实证朴素实现会超发 258%。详见 [docs/05-压测报告.md](docs/05-压测报告.md)。

## 技术栈

- **PC 客户端**：Electron + Vue 3 + TypeScript + Pinia + Element Plus
- **服务端**：Go + Gin + GORM + gorilla/websocket（原生 WebSocket + 自定义信封协议）
- **存储**：MySQL 8 + Redis 7 + 本地磁盘（文件存储，接口已兼容 MinIO/S3）
- **工程化**：pnpm Workspace（前端）+ Go Module（服务端）+ Docker Compose

## 技术亮点

**群红包高并发争抢（核心）**。千人群抢同一个红包，与电商超卖同源：「检查库存」与「扣减库存」若不原子，并发下必然超发。方案是 **Redis Lua 脚本**（单线程原子执行「判重 → 出栈 → 标记」三步）+ **数据库唯一索引兜底**双层防护，并把金额拆分预置到发红包（低频）路径，使抢红包热路径上只剩一次 O(1) 的 `RPOP`、无任何计算。

实测 2995 并发抢 300 份：**恰好 300 人成功、金额 100% 守恒、零重复领取、零失败**。同时用故意写成「先查后写」的对照实现验证问题真实存在——1000 并发下**超发 258 份、多发 258 元、库存被扣成 -258**。五种方案的推演与否决理由见 [docs/01-项目系统架构.md](docs/01-项目系统架构.md#第四部分-高并发专题群红包争抢)。

**消息时序保证**。为每个会话维护独立递增的 `seq`（Redis `INCR` 生成），而非依赖时间戳（多端时钟漂移会乱序）或自增主键（分库后失效）。一个字段同时支撑消息保序、增量同步（`seq > lastSeq`）与未读数计算（`maxSeq - lastReadSeq`）。Redis 冷启动数据丢失时会自动对齐数据库水位，避免 seq 冲突。

**Go 并发模型**。每条 WS 连接由读写两个 goroutine 驱动，所有写操作收敛到 `WritePump` 单点，业务侧只向 channel 投递——用 channel 传递所有权替代加锁，从根本上消除并发写同一连接的数据竞争。连接注册表读多写少，`register`/`unregister` 经 channel 汇入 Hub 单 goroutine 串行处理，读取用 `RWMutex`。

**背压与降级**。发送队列有界（64 槽）且非阻塞投递，队列满则丢弃并告警，避免一个网络拥塞的慢客户端在扇出循环中拖垮整个会话的推送；丢弃的消息由客户端重连后的增量同步补回。降级策略按后果区分取舍：限流依赖的 Redis 故障时**放行**（可用性优先），seq 生成的 Redis 故障时**降级查库**（正确性优先）。

**消息可靠性闭环**。`reqId` 贯穿客户端生成、服务端幂等键（`uk_sender_req` 唯一索引）、ACK 回传全链路；幂等命中也返回 ACK，避免客户端因收不到确认而陷入重试活锁；客户端乐观更新先渲染 `sending` 气泡，ACK 到达后替换为真实 `msgId`。

**架构解耦**。gateway 通过函数钩子（`OnMessageSend` 等）由业务模块在装配期注入，配合最小接口 `MessagePusher`，切断了 gateway 与 message 模块的循环依赖；handler 只做协议转换，业务逻辑全部在 service，故单测可直接测 service 并用内存 sqlite 替换 MySQL。

## 功能实现

| 模块 | 已实现能力                                                                                                                             |
| ---- | -------------------------------------------------------------------------------------------------------------------------------------- |
| 用户 | 注册、登录、JWT 双 Token（Access 2h / Refresh 7d）、刷新、登出、资料与密码修改、搜索                                                   |
| 好友 | 搜索、申请、同意/拒绝、列表、备注、删除                                                                                                |
| 群聊 | 建群、邀请、移除、退群、解散、转让、公告、改群名、群昵称、三级角色权限                                                                 |
| 消息 | 文本/表情/图片/文件/红包/系统消息、历史翻页、增量同步、离线补偿、已读回执、未读数、2 分钟撤回、幂等去重                                |
| 红包 | 发红包（二倍均值拆分，总额守恒）、抢红包（Redis Lua 原子扣减）、详情与手气最佳、防重复领取；客户端含红包气泡、抢红包交互与实时已领进度 |
| 上传 | 图片（≤10MB 白名单）、文件（≤50MB 拦截可执行类型）、随机文件名防路径穿越                                                               |
| 工程 | 优雅关闭、连接池、Redis 限流、结构化日志、AutoMigrate                                                                                  |

**质量状态**：39 项服务端单元测试在 `-race` 下全部通过（redpacket 12 项、conversation 8 项、upload 8 项、group 6 项、friend 4 项、message 1 项），`go vet`、ESLint、`vue-tsc` 零告警。其中红包并发测试以 200 goroutine 同时争抢，直接覆盖并发路径；连接层（Hub / 读写 goroutine）无测试覆盖，其正确性由代码审查与 `gorilla/websocket` 使用约定保证。

## 文档索引

| 文档                                                   | 内容                                                                                                           |
| ------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------- |
| [docs/01-项目系统架构.md](docs/01-项目系统架构.md)     | **统一主文档**：技术选型、系统架构、核心机制（连接/时序/可靠性）、红包高并发专题、设计模式、实现程度与演进路线 |
| [docs/02-数据库设计.md](docs/02-数据库设计.md)         | ER 关系、MySQL DDL、Redis Key 设计                                                                             |
| [docs/03-接口与协议设计.md](docs/03-接口与协议设计.md) | REST API 清单、WebSocket 事件协议、错误码                                                                      |
| [docs/04-开发计划.md](docs/04-开发计划.md)             | 里程碑、任务拆解、工程规范                                                                                     |
| [docs/05-压测报告.md](docs/05-压测报告.md)             | **压测方法、实测数据、超发对照实验、数据清理、复现步骤**                                                       |
| [docs/06-面试准备手册.md](docs/06-面试准备手册.md)     | **面试向速查**：项目自述、后端原理串讲（协议/Go/并发/网络）、深挖技术点、踩坑实录、AI 协作方法论、追问速查表   |

想快速了解本项目，只读 [docs/01-项目系统架构.md](docs/01-项目系统架构.md) 即可，其余几份是它的细节支撑与场景化延伸。

## 目录结构

```
apps/client      Electron PC 客户端（Vue3 渲染层）
server/          Go 服务端（Gin + WS 网关，独立 Go module）
  ├── cmd/server/   入口：装配与优雅退出
  ├── cmd/loadtest/ 红包压测工具 + 测试数据清理
  ├── gateway/   长连接网关：Hub 连接管理、Envelope 协议、事件分发
  ├── modules/   业务模块：auth/user/friend/group/conversation/message/upload/redpacket
  ├── pkg/       横切能力：jwt/middleware/ratelimit/errcode/response/logger/pprof
  └── store/     基础设施：MySQL、Redis
packages/shared  前后端共享协议与类型（TS）
docs/            设计文档
docker-compose.yml
```

## 快速开始

```bash
# 1. 启动基础设施（MySQL / Redis）
docker compose up -d

# 2. 启动服务端（自动执行 GORM AutoMigrate 建表）
cd server && go run ./cmd/server

# 3. 启动 PC 客户端（Electron + Vite HMR）
npx pnpm@9 install
npx pnpm@9 dev:client
```

上传文件默认落盘到 `server/uploads`，经静态路由 `/uploads` 直出，可通过配置项 `upload.dir` 与 `upload.urlPrefix` 调整。

**可选：性能剖析与压测**

```bash
# 开启 pprof（独立端口，默认关闭，仅监听回环地址）
MW_PPROF_ENABLED=true go run ./cmd/server
go tool pprof -top 'http://127.0.0.1:6060/debug/pprof/profile?seconds=30'

# 红包并发压测（结束后自动清理本轮测试数据）
cd server && go run ./cmd/loadtest -users 1000 -count 100
```

## 后续计划

近期以**性能归因**为主：用已接入的 pprof 剖析压测过程，定位红包吞吐在 1000 并发后不再上升的瓶颈（当前仅有猜测）；补服务端埋点区分服务端耗时与客户端开销；消息扇出改异步 worker pool；引入 golangci-lint。中期方向为引入消息总线实现多节点水平扩展。完整计划见 [docs/01-项目系统架构.md](docs/01-项目系统架构.md#第七部分-演进路线)。

已完成的近期项：会话列表 N+1 查询改批量、冒泡排序换 `sort.Slice`、群成员列表加 Redis 缓存、pprof 独立端口接入、压测数据自动清理。连接层压测与 Hub 并发测试不在当前计划内。

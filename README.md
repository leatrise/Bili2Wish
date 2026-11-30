# Bili2Wish

同步指定 B 站 UP 主的公开投稿，在浏览器查看视频列表并通过标题识别视频对应的游戏。

后端使用 Go 和 SQLite，前端使用 Vue 3 和 Vite。开发时可以分开启动，部署时通过 Docker Compose 运行一个服务，由 Go 同时提供 API 和前端静态文件。投稿快照保存在本地 JSON 文件里，同步队列保存在 SQLite 中。

## Docker 启动

```powershell
Copy-Item .env.example .env
```

可以在界面添加 UP 主，也可以在 `.env` 里用 `BILI_CREATORS` 预设列表，格式为 `UID:显示名称,UID:显示名称`。省略显示名称时，界面使用 B 站昵称。同一 UID 同时存在时，界面使用环境变量中的配置。

建议在 `.env` 里填写 `BILI_COOKIE`，使用本人已登录的 B 站网页会话。在浏览器登录 B 站后，打开任意 UP 主空间的投稿页，在开发者工具的「网络」里找到发送至 `api.bilibili.com` 的请求，将请求头 `Cookie` 的值填在 `BILI_COOKIE='…'` 中。Cookie 至少需要包含 `SESSDATA`，其值按原样保存。留空时会以匿名方式请求。请把 Cookie 保存在本机的 `.env` 或后端环境变量里。

要启用 AI，填写 `AI_BASE_URL` 和 `AI_MODEL`。`AI_BASE_URL` 是兼容 Chat Completions 服务的基址，如 `https://api.example.com/v1`。后端会请求 `POST /chat/completions`。服务要求 Bearer 认证时，再填写 `AI_API_KEY`。在 Docker Desktop 里连接宿主机上的模型服务，可以用 `http://host.docker.internal:端口/v1`。

```powershell
docker compose up -d --build
```

打开 [http://localhost:8080](http://localhost:8080)，在侧栏点击「添加 UP 主」，填写 B 站 UID 或个人空间链接，显示名称可选。保存后会选中新添加的 UP 主，点击「同步投稿」即可采集。Compose 默认只在本机开放端口，`catalog` 数据卷保留界面添加的 UP 主、已完成的投稿快照、队列暂停状态和待执行任务。重建容器时继续使用同一个数据卷即可恢复。修改 `.env` 后再次运行 `docker compose up -d` 会应用新配置。

## 本地开发

需要 Go 1.26 和 Node.js 22.12 或更新版本。Go 从进程环境读取配置。以 PowerShell 为例，在项目根目录执行以下命令，并将占位值替换为实际配置。

```powershell
$env:BILI_CREATORS = '123456:UP 主名称,234567'
# 使用 B 站登录态时，在后端进程环境中设置 BILI_COOKIE。
# 启用 AI 时另外设置 AI_BASE_URL、AI_MODEL 和服务所需的 AI_API_KEY。
go run .
```

在另一个终端从项目根目录启动前端。

```powershell
Set-Location web
npm ci
npm run dev
```

打开 [http://localhost:5173](http://localhost:5173)。Vite 把 `/api` 转发到后端的 `127.0.0.1:8080`。也可以运行 `npm run build`，再从项目根目录启动 Go 服务，通过 `8080` 直接访问编译后的页面。

## 同步与游戏识别

- 同步按页读取 B 站网页端投稿列表，直到收到上游报告的全部公开稿件。一次同步一位 UP 主。接口遇到平台风控、分页缺失或同步期间总数变化时，页面会显示失败原因，上一次成功同步的快照可继续浏览。
- 顶栏的「暂停队列」会中断正在进行的同步请求并停止启动等待项。当前同步保留已拉完的页，点击「继续队列」后从未完成的页继续。暂停时间不计入同步超时。队列状态和未完成任务保存在 `queue.sqlite` 中。重建容器后保留暂停状态，再继续时中断的任务从第一页重新同步。
- 配置 Cookie 后，后端每次同步前通过 B 站接口验证登录态。会话过期时更新 `BILI_COOKIE` 并重启服务。登录后仍可能遇到 B 站请求限制。
- 首页卡片右下角显示已设置的兴趣度。进入视频详情页，可按已同步的标题识别游戏。结果写入 SQLite，详情页根据已保存的商品标识直达 IsThereAnyDeal、Steam、PlayStation Store（港区）和 Nintendo（美区）商品详情页。识别不明确时显示「无法仅凭标题判断」。
- CSV 商品列为 `itad_slug`、`steam_appid`、`playstation_product_id`、`nintendo_slug`。填写各平台详情页的 slug 或 ID，未知留空。旧表仍可导入，旧搜索词列仅用于保留历史数据。
- 视频详情页点「查询商店」后，模型选择搜索词，后端查询 Steam 商品目录，并检索 IsThereAnyDeal、港区 PlayStation 和美区 Nintendo 的商品页面。模型从实际候选中匹配游戏本体，命中的平台商品 ID 会保存到 SQLite，也可随 CSV 导出。未命中的平台保留原有记录。
- AI 密钥只在后端使用。页面显示 AI 配置状态和识别结果。
- 顶栏的「导出视频数据」会把所有已完成同步的投稿下载为 UTF-8 CSV，每行包含所属 UP 主 UID。`created` 为 Unix 时间戳（秒）。在表格软件中导入时，将 `uid` 列设为文本可保留完整数字。
- 「导入视频数据」接受本系统导出的 CSV。请先在目标部署配置表内的 UP 主 UID，并等对应同步任务结束。导入按 UID 和 BV 号更新或新增视频，其余视频继续保留。
- 视频列表的「导出本 UP 主」导出所选 UP 主已保存的全部视频，包含其合集成员。「导入本 UP 主」按 UID 筛选 CSV。搜索和分页不影响这两个操作。
- 两个导入入口都会在选完文件后询问导入方式。「覆盖导入」按带编组列的 CSV 更新编组，明确未编组的成员会退出原编组。「兼容导入」保留已有归属和合集标题，向未编组视频补充编组。两种方式都会按 BV 号新增或更新导入范围内的视频和游戏识别结果。变更跨 UP 主合集主视频时，如会改动导入范围外的成员，请用包含这些记录的 CSV 全量导入。
- 点击「多选」后，可以勾选投稿、「本页全选」或「选择全部搜索结果」。勾选至少两条后点击「编组」并输入集合标题。第一条勾选的投稿成为主视频，集合封面取自主视频。也可以点击「合并到已有视频」，指定目标 UP 主和 BV 号。源视频标记为 `merged`，多个源视频可以指向同一个主视频。合并整组时，原成员跟随到最终主视频。合并关系和集合标题保存在 SQLite，导出 CSV 携带 `status`、`merged_into_uid` 和 `merged_into_bvid`，导入时可恢复关系。
- 视频集合拥有独立的 ID。成员卡片上的「设为主视频」会更换主视频并沿用原集合 ID。两组相互合并时保留目标集合的 ID。CSV 的 `collection_id`、`collection_title` 和主视频字段可以恢复合集及封面。导入时沿用已有合集的 ID，恢复新合集时优先保留文件中的 ID，遇到目标库已使用的 ID 会分配新 ID。旧版 CSV 仍可导入。
- 默认视频列表和搜索结果都按合集展示。点击封面或标题进入 `/collections/{id}` 的合集详情页，左侧显示合集信息，右侧列出视频。主视频排在首位，其余成员按发布时间倒序排列。
- 视频卡片和合集成员会打开 `/videos/{uid}/{bvid}` 的站内详情，显示同步到的简介、作者、发布时间、时长和合集归属。详情内的「在 B 站播放」链接可打开原视频播放页。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/api/health` | 查看服务和 AI 配置状态 |
| GET | `/api/creators` | 获取配置的 UP 主、同步状态和进度 |
| POST | `/api/creators` | 传 `uid`（UID 或空间链接）和可选的 `label`，添加 UP 主 |
| GET | `/api/queue` | 获取队列暂停状态和等待项数量 |
| PUT | `/api/queue` | 传 `paused` 布尔值以暂停或继续队列 |
| POST | `/api/creators/{uid}/sync` | 将 UP 主加入同步队列 |
| GET | `/api/creators/{uid}/videos?page=1&q=` | 分页浏览投稿，支持标题或 BV 号搜索 |
| GET | `/api/videos/export` | 下载所有已同步投稿的 CSV |
| POST | `/api/videos/import` | 上传 CSV 文件正文并合并视频数据 |
| POST | `/api/videos/merge` | 传 `sources` 数组和 `target` 对象为视频建立合并关系，每项包含 `uid` 和 `bvid` |
| GET | `/api/video-collections/{id}` | 查询集合的主视频和成员标识 |
| GET | `/api/creators/{uid}/videos/{bvid}` | 查询一条已同步视频的详情 |
| PUT | `/api/video-collections/{id}/main` | 传成员的 `uid` 和 `bvid` 以更换主视频 |
| POST | `/api/analyze` | 传 `uid` 和 `bvid` 识别已同步视频对应的游戏，返回 `game`（无法判断时为 `null`）和 `model` |

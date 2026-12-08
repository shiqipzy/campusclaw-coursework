# CampusClaw · 班级答疑与错题复习系统

CampusClaw 是面向教师和学生的班级学习工作台。教师可以上传讲义、配置助手和技能、布置作业并复核评分。学生可以检索本班讲义、向助手提问、提交作业，以及把错题加入复习清单。

## 快速启动

1. 安装 Docker Engine 或 Docker Desktop，并启用 Docker Compose 和 Linux 容器。Windows 也可以在 WSL 中运行以下 Docker 命令。
2. 复制 [`.env.example`](.env.example) 为 `.env`。设置数据库和 RabbitMQ 密码、班级测试账号口令、至少 32 字符的 `JWT_SECRET`，以及至少 24 字符的 `MCP_AUTH_TOKEN`。
3. 如需使用自动批改、流式答疑和错题讲解，在服务端配置 `AI_API_KEY`。默认使用 DeepSeek V4.1 Flash（`AI_MODEL=deepseek-flash`，`AI_REASONING_EFFORT=high`）。未配置模型密钥时，可体验登录、讲义检索、提交作业和教师手动评分。
4. 在仓库根目录执行：

   ```sh
   docker compose up -d --build --wait
   ```

| 页面 | 默认地址 |
| --- | --- |
| 班级作业与错题复习 | [localhost:8080/classroom.html](http://localhost:8080/classroom.html) |
| 讲义上传与检索 | [localhost:8080](http://localhost:8080/) |
| 助手、技能与 MCP | [localhost:8080/assistant.html](http://localhost:8080/assistant.html) |
| API 文档 | [Swagger](http://localhost:8080/swagger/) · [OpenAPI](http://localhost:8080/openapi.json) |

A 班测试账号为 `teacher_a` 和 `student_a1`，B 班为 `student_b1`，设置 `TEACHER_B_PASSWORD` 后还会创建 `teacher_b`。密码取自本机 `.env`。初始化后修改环境变量不会重置已有账号密码。

`WEB_PORT` 可调整浏览器访问端口。用 `docker compose down` 停止服务并保留数据卷。

## 核心功能

- **作业与批改**。教师发布作业，学生在截止前提交并获取异步任务编号。RabbitMQ 将任务交给独立 worker，失败后可重试。同一学生对同一作业的重复提交返回原任务，教师复核分数优先。
- **错题复习**。学生查看批改反馈、确认复习日期并记录再次作答。教师调整分数后，错题状态随生效评分更新，历史作答仍可查看。
- **可追溯答疑**。MySQL 全文检索与 BGE、Qdrant 向量检索结合，按班级和助手绑定范围检索讲义。答案中的引用可打开原文并定位字符范围。首次启动会下载向量模型，索引逐步建立，向量服务暂不可用时使用关键词检索。
- **助手与 MCP**。教师可配置提示词、上传技能并绑定工具。连接内置 `campus-tools` 后，可为技能绑定 `knowledge_hint@campus-tools` 和 `my_mistake_summary@campus-tools`。前者提供知识点提示，后者仅汇总当前学生本人已确认的有效错题。教师可在调用记录中查看工具执行结果。
- **班级隔离**。后端根据登录身份检查讲义、作业和工具的归属，学生会话仅本人可读，模型密钥和工具令牌保存在服务端。

## 技术结构

| 组件 | 职责 |
| --- | --- |
| Nginx、React 和原生 JavaScript | 提供作业工作台、讲义和助手页面，并代理 API |
| Go API 与批改 worker | 处理认证、课程业务、流式对话、异步批改和调用审计 |
| MySQL、RabbitMQ | 保存业务数据和任务状态，投递批改任务 |
| Qdrant、本地 BGE | 生成和检索讲义向量 |
| 独立 MCP 服务 | 提供知识点提示、本人错题摘要、公式提示和单位换算 |

## 开发检查

- `make check` 运行 Go 测试、前端构建和独立 Compose 环境中的作业回归。端口冲突时可用 `make check PORT=18085`。
- `make check-security` 运行密钥和依赖扫描，需要安装 `gitleaks` 和 `govulncheck`。
- 需要运行真实模型接口或浏览器测试时，请使用独立的 Compose 项目名和端口。测试会创建材料、作业和会话。

早期课程阶段的文档可见 [阶段验收说明](docs/阶段验收说明.md)。

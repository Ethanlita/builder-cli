# xb 总体设计（草稿）

English version: [overview.md](./overview.md)

本文给出 `xb` 的命令范围、各部分的做法和分期。各部分开工前另有单独的设计文档，本文只记录已经确定的方向和依赖。目标和面向 agent 的原则沿用 [README](../../README.md)，本文与 README 不一致之处以本文为准，并在"对 README 的修改"中列出。

## 概念

- **环境**：一套独立的 XBuilder 部署（线上海外、线上国内、staging 等），账号、项目和课程互不相通。见[登录设计](./auth.zh.md)
- **会话**：一个环境加上在该环境登录的一个账号。见[登录设计](./auth.zh.md)
- **项目**：XBuilder 中的一个 Project，类型为 `game`、`guided-course` 或 `playground-course`。项目以 `owner/name` 寻址，有单调递增的 `revision`，内容是"路径 → 文件地址"的映射
- **项目目录**：本机上与一个云端项目对应的目录，根目录下的 `.xb/config.json` 记录它属于哪个环境和哪个项目。项目目录本身是事实源，`xb` 不维护本机项目的注册表
- **课程**：按 goplus/builder#3835 的命名，一门 Course 由若干 Lesson 组成，Lesson 可以分组到 Unit 中。每个 Lesson 背后是一个 `guided-course` 或 `playground-course` 类型的项目

## 命令总览

| 分组 | 命令 | 说明 |
| - | - | - |
| 登录与环境 | `xb auth login/status/switch/logout`、`xb env add/list/remove` | 见[登录设计](./auth.zh.md) |
| 项目同步 | `xb clone`、`xb new`、`xb pull`、`xb push` | 在项目目录和云端项目之间同步 |
| 项目发布 | `xb release`（名称待定） | 为项目创建 release |
| 课程管理 | `xb course …` | 管理 Course、Unit 和 Lesson 的排列 |
| 浏览器 | `xb run [路径]`、`xb edit [路径]` | 在浏览器中的 XBuilder 里运行或编辑本机项目 |
| 本地检查 | `xb info`、`xb check`、`xb asset`、`xb export` | 不需要登录 |
| Skill | `xb skill install/list/remove/update` | 为 agent 安装 XBuilder 相关的 skill |

接受项目目录的命令都默认作用于当前目录。`xb run` 和 `xb edit` 可以给出路径，不接受项目名。

## 登录

分两期：

- **第一期：令牌登录**。实现环境、会话、凭证保存和 `xb auth login --with-token`，在 staging 上走通。不依赖尚未上线的后端改动
- **第二期：浏览器登录**。按 Account facades 接入，依赖 goplus/builder-backend#422 上线，以及回环地址任意端口的后端改动。可以先按设计提交 PR

第一期需要对登录设计做一处调整：`xb env add` 的 `--client-id` 改为可选，因为令牌登录用不到它。

## 项目同步与发布

现有接口已经够用：

- `GET /projects/{owner}/{project}` 读取项目，`PATCH` 更新项目。更新时带上 `expectedRevision`，云端版本已变化时返回 409
- 文件通过 `/upload-sessions` 上传，通过 `/file-objects/{hash}` 查重，内容相同的文件不重复上传
- `POST /projects/{owner}/{project}/releases` 创建 release，带 `expectedProjectRevision`

要在设计中确定的问题：

- 项目目录与云端文件映射的对应方式，以及哪些本地文件不上传
- `.xb/` 中保存上次同步的快照，用来判断本地改动，使 `xb pull` 遇到本地也改过的文件时能列出它们，而不是覆盖
- `xb push` 用 `expectedRevision` 防止覆盖别处的修改
- `--dry-run` 的输出
- 学习者看到的是草稿还是最新 release。如果是 release，更新一门课后需要再执行发布命令，goplus/builder#3794 要求的"用原链接重跑看到新内容"才成立。需要在后端实现合入后核实

## 课程管理

课程使用新的 `/tutorials/courses` 接口（规范 goplus/builder#3894，后端 goplus/builder-backend#445），不对旧的 Course 和 Course Series 接口做适配。

Lesson 的内容是项目，由项目同步的命令处理。goplus/builder#3794 中最常用的"原地更新单门课"就是对该 lesson 的项目执行 `xb push`（必要时再发布），课程 ID 和链接保持不变，版本检查使用项目的 `revision`。

课程命令只负责：

- 列出、查看、创建、修改和删除 Course
- 编辑 Unit
- 把 Lesson（以项目地址引用）加入或移出 Course 或 Unit，调整顺序

本地课程目录与平台 Course 的对应关系按环境分别记录。

## 在浏览器中运行和编辑

`xb run` 在浏览器中的 XBuilder 里运行本机项目，`xb edit` 在浏览器中的 XBuilder 里编辑本机项目。`xb` 不提供本机运行。

浏览器 runner 与本机运行的差异：

| 方面 | 浏览器中的 XBuilder | 本机 |
| - | - | - |
| game 的执行 | `ispx.wasm`（ixgo 解释器）加 Godot Web 引擎 | `spx run`（解释）或 `spx runnative`（原生），Godot 桌面引擎 |
| spx 版本 | 由 XBuilder 部署固定 | 取决于本机安装的 spx |
| 宿主能力 | XBuilder 提供引导、执行位置上报、录制回放等 | 没有 |
| playground-course | 课程程序由 `xgoexec.wasm` 执行，与内嵌游戏同时运行 | 课程程序没有本机宿主，无法运行 |
| guided-course | 打开作者指定的 XBuilder 页面，由 Copilot 引导 | 没有程序，无法运行 |

XBuilder 是用户和学习者实际看到结果的地方，两种课程项目也只能在浏览器中运行，因此 `xb run` 只做浏览器运行。需要原生运行 game 项目时直接使用 spx 的命令。

浏览器读取本机项目的方式由 goplus/builder#3793 决定：

- 如果 #3793 采用由 CLI 启动的本地进程，`xb run` 和 `xb edit` 就启动这个进程，并打开浏览器
- 如果 #3793 采用浏览器直接读写目录，`xb run` 和 `xb edit` 只负责打开浏览器

本机进程提供的服务只监听 `127.0.0.1`，地址中带一次性随机令牌，并校验请求来源。

后续方向（不在前几期）：

- `xb run` 把项目的输出、运行时错误和 panic 调用栈打到终端，出错时以非零退出码结束
- 非交互的观察点，例如 `xb run --watch main.spx:12 --print score`，运行到该行时把变量值以 JSON 输出，不暂停项目。ixgo 已有的调试回调足以支持
- 截图、状态快照和输入回放，利用 spx 已有的相关能力
- 实现 Debug Adapter Protocol，让编辑器可以连接并设置断点。暂停需要 spx 的帧循环配合，需要与 ixgo、spx 的负责人确认

这些方向需要浏览器与本机 `xb` 进程之间的通道，不依赖 #3793 的选择。

## 本地检查

`xb info`、`xb check`、`xb asset`、`xb export` 不访问后端。`xb check` 复用 XBuilder 的语言服务（builder 的 `tools/spxls`，基于 xgolsw），使检查结果与 IDE 一致。`xb export` 导出的形式待定。

## Skill

参照 aws-cli 的 `aws agent-toolkit add-skill/remove-skill/update-skill/list-installed-skills`：

- `xb skill install <名称>`、`xb skill list`、`xb skill remove <名称>`、`xb skill update`
- 识别本机的 agent（Claude Code、Codex 等），安装到各自的 skill 目录，用 `--project` 和 `--global` 选择当前项目或全局
- 不提供交互式向导。无法确定要安装给哪个 agent 时报错，并说明应加的参数

skill 的来源待定：打包在 `xb` 中可以保证 skill 描述的命令与 `xb` 版本一致；从仓库获取则可以直接使用 spx 仓库的 `skills/spx-project`、xbuilder-courses 的课程写作 skill 等现有内容。

## 分期

1. 登录第一期（令牌登录）
2. 项目同步与发布
3. 课程管理，依赖 goplus/builder-backend#445
4. 登录第二期（浏览器登录），依赖 goplus/builder-backend#422 和回环地址的后端改动
5. 在浏览器中运行和编辑，依赖 goplus/builder#3793

本地检查和 skill 不依赖后端，可以穿插进行。

## 对 README 的修改

- `xb run` 改为在浏览器中的 XBuilder 里运行，删除"等同于 `xgo run .`"
- 增加 `xb edit`、发布命令、`xb course`、`xb skill` 和 `xb env`
- 登录部分按[登录设计](./auth.zh.md)修改
- 说明项目类型和课程的概念

## 待定

- 发布命令的名称
- 学习者看到的是草稿还是 release
- `xb export` 的形式
- skill 的来源

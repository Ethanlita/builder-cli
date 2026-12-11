# Design: xb overview (draft)

中文版：[overview.zh.md](./overview.zh.md)

This document sets out the command scope of `xb`, how each part works, and the phases. Each part gets its own design document before work starts. This one records only the directions and dependencies already decided. Goals and agent-facing principles follow the [README](../../README.md). Where this document and the README disagree, this document applies, and the differences are listed under "Changes to the README".

## Concepts

- **Environment**: a separate XBuilder deployment (global production, China production, staging, and so on). Accounts, projects, and courses are not shared between environments. See the [sign-in design](./auth.md)
- **Session**: an environment plus one account signed in to it. See the [sign-in design](./auth.md)
- **Project**: an XBuilder Project of type `game`, `guided-course`, or `playground-course`. A project is addressed as `owner/name`, has a monotonically increasing `revision`, and its content is a map from paths to file URLs
- **Project directory**: a local directory that corresponds to one cloud project. `.xb/config.json` at its root records the environment and the project. The project directory is the source of truth. `xb` keeps no registry of local projects
- **Course**: following the naming in goplus/builder#3835, a Course consists of Lessons, which may be grouped into Units. Each Lesson is backed by a project of type `guided-course` or `playground-course`

## Commands

| Group | Commands | Notes |
| - | - | - |
| Sign-in and environments | `xb auth login/status/switch/logout`, `xb env add/list/remove` | See the [sign-in design](./auth.md) |
| Project sync | `xb clone`, `xb new`, `xb pull`, `xb push` | Sync between a project directory and a cloud project |
| Project release | `xb release` (name to be decided) | Create a release of a project |
| Courses | `xb course …` | Manage Courses, Units, and the order of Lessons |
| Browser | `xb run [path]`, `xb edit [path]` | Run or edit a local project in XBuilder in the browser |
| Local checks | `xb info`, `xb check`, `xb asset`, `xb export` | No sign-in needed |
| Skills | `xb skill install/list/remove/update` | Install XBuilder skills for agents |

Commands that take a project directory default to the current directory. `xb run` and `xb edit` accept a path, not a project name.

## Sign-in

Two phases:

- **Phase 1: token sign-in.** Environments, sessions, credential storage, and `xb auth login --with-token`, working end to end on staging. It does not depend on backend changes that are not deployed yet
- **Phase 2: browser sign-in.** Uses Account facades and depends on goplus/builder-backend#422 being deployed, plus the backend change for loopback redirect ports. A PR can be prepared from the design before then

Phase 1 needs one change to the sign-in design: `--client-id` on `xb env add` becomes optional, because token sign-in does not use it.

## Project sync and release

The existing API is sufficient:

- `GET /projects/{owner}/{project}` reads a project and `PATCH` updates it. An update carries `expectedRevision` and gets 409 if the cloud revision has changed
- Files are uploaded through `/upload-sessions` and deduplicated through `/file-objects/{hash}`, so identical files are not uploaded again
- `POST /projects/{owner}/{project}/releases` creates a release, with `expectedProjectRevision`

Questions for the design:

- How a project directory maps to the cloud file map, and which local files are not uploaded
- A snapshot of the last sync kept in `.xb/` to detect local changes, so that `xb pull` lists files changed on both sides instead of overwriting them
- `xb push` uses `expectedRevision` so it never overwrites changes made elsewhere
- The output of `--dry-run`
- Whether learners see the draft or the latest release. If they see the release, updating a lesson also needs the release command before the requirement in goplus/builder#3794, rerunning with the original link and seeing the new content, holds. To be checked once the backend implementation is merged

## Courses

Courses use the new `/tutorials/courses` API (spec goplus/builder#3894, backend goplus/builder-backend#445). The old Course and Course Series APIs are not supported.

Lesson content is a project and is handled by the project sync commands. The most common operation in goplus/builder#3794, updating one lesson in place, is `xb push` on that lesson's project (followed by a release if needed). The course ID and link stay the same, and the project's `revision` provides the version check.

The course commands only:

- List, show, create, update, and delete Courses
- Edit Units
- Add Lessons (referenced by project address) to a Course or Unit, remove them, and reorder them

The mapping between a local course directory and a Course on the platform is recorded per environment.

## Running and editing in the browser

`xb run` runs a local project in XBuilder in the browser, and `xb edit` edits it there. `xb` does not run projects natively.

Differences between the browser runner and running locally:

| Aspect | XBuilder in the browser | Local |
| - | - | - |
| Running `game` | `ispx.wasm` (the ixgo interpreter) with the Godot web engine | `spx run` (interpreted) or `spx runnative` (native), with the Godot desktop engine |
| spx version | Fixed by the XBuilder deployment | Whatever spx is installed locally |
| Host capabilities | XBuilder provides guidance, execution position reporting, recording and replay, and more | None |
| `playground-course` | The course program runs in `xgoexec.wasm` alongside the embedded game | The course program has no local host and cannot run |
| `guided-course` | Opens the XBuilder page chosen by the author, with Copilot guiding the learner | There is no program to run |

XBuilder is where users and learners actually see the result, and both course project types can only run in the browser, so `xb run` only runs in the browser. To run a `game` project natively, use the spx commands directly.

How the browser reads a local project is decided by goplus/builder#3793:

- If #3793 uses a local process started by the CLI, `xb run` and `xb edit` start that process and open the browser
- If #3793 has the browser read and write the directory directly, `xb run` and `xb edit` only open the browser

A local process listens only on `127.0.0.1`, carries a one-time random token in its URL, and checks the origin of requests.

Later directions (not in the first phases):

- `xb run` prints the project's output, runtime errors, and panic stacks to the terminal, and exits with a non-zero code on error
- Non-interactive watch points, such as `xb run --watch main.spx:12 --print score`, which print variable values as JSON when execution reaches the line, without pausing the project. ixgo's existing debug callback is enough for this
- Screenshots, state snapshots, and input replay, using what spx already has
- Implementing the Debug Adapter Protocol so editors can attach and set breakpoints. Pausing needs cooperation from the spx frame loop and must be confirmed with the owners of ixgo and spx

These directions need a channel between the browser and the local `xb` process. They do not depend on the choice in #3793.

## Local checks

`xb info`, `xb check`, `xb asset`, and `xb export` do not access the backend. `xb check` reuses XBuilder's language server (`tools/spxls` in builder, based on xgolsw), so its results match the IDE. The form of `xb export` is to be decided.

## Skills

Modeled on `aws agent-toolkit add-skill/remove-skill/update-skill/list-installed-skills` in the AWS CLI:

- `xb skill install <name>`, `xb skill list`, `xb skill remove <name>`, `xb skill update`
- Detects local agents (Claude Code, Codex, and others) and installs into each one's skill directory. `--project` and `--global` choose the current project or the global location
- No interactive wizard. If the target agent cannot be determined, the command fails and says which flag to add

Where skills come from is to be decided. Bundling them in `xb` keeps the commands they describe in step with the `xb` version. Fetching them from repositories allows using existing content directly, such as `skills/spx-project` in the spx repository and the course writing skills in xbuilder-courses.

## Phases

1. Sign-in phase 1 (token sign-in)
2. Project sync and release
3. Courses, depending on goplus/builder-backend#445
4. Sign-in phase 2 (browser sign-in), depending on goplus/builder-backend#422 and the loopback backend change
5. Running and editing in the browser, depending on goplus/builder#3793

Local checks and skills do not depend on the backend and can be done in between.

## Changes to the README

- `xb run` runs in XBuilder in the browser. Remove "equivalent to `xgo run .`"
- Add `xb edit`, the release command, `xb course`, `xb skill`, and `xb env`
- Update the sign-in section according to the [sign-in design](./auth.md)
- Describe project types and courses

## Open questions

- Name of the release command
- Whether learners see the draft or the release
- Form of `xb export`
- Where skills come from

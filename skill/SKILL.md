---
name: opencode-go-runner
description: Use for Command Code GOAT or OpenCode Go model lists, API workers, mixed parallel reviews, or 오픈코드고 병렬 분석. Runs workspace coding agents and independent text requests from Codex on Windows, Linux and macOS without OpenCode CLI.
---

Linux x64 and macOS arm64: use the registered launcher from any working directory. Pass a UTF-8 JSON array on stdin for inference.

```sh
skill=$(CDPATH= cd -P "${CODEX_HOME:-$HOME/.codex}/skills/opencode-go-runner" && pwd -P) || exit 1
name=$(cat "$skill/runner.name") || exit 1
case "$name" in ""|*/*|.|..) exit 1 ;; esac
exe="$(dirname "$skill")/$name"
[ -x "$exe" ] || { echo "Run the executable with -install-skill." >&2; exit 1; }
"$exe" -check
```

Windows x64: resolve the registered junction in PowerShell before each invocation.

```powershell
$codexRoot = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME '.codex' }
$link = Get-Item -LiteralPath (Join-Path $codexRoot 'skills\opencode-go-runner') -ErrorAction Stop
$target = @($link.Target)[0]
if (!$target) { throw 'Run the executable with -install-skill.' }
$nameFile = Join-Path $target 'runner.name'
$name = [IO.File]::ReadAllText($nameFile)
if (!$name -or $name -ne [IO.Path]::GetFileName($name)) { throw 'Invalid runner.name. Run -install-skill again.' }
$exe = Join-Path (Split-Path -Parent $target) $name
if (!(Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'Run the moved executable with -install-skill.' }
```

Keep the inherited Codex thread ID. Use `-provider opencode` or `-provider commandcode` for the requested service. Use `-models` for the public compatible chat catalog without credentials. Account access can vary. Run `-check` for each selected provider before inference. If key_present is false, ask the user to privately set key in the matching provider section of config.ini beside the executable. Never read or display the key, include it in prompts, or request it in chat.

Split the requested work into independent jobs. Send only authorized, relevant excerpts to the requested service. Set each job's provider to `opencode` or `commandcode` explicitly when requested, especially in mixed batches. Otherwise the INI default applies. Keep the same job ID for follow-ups and use distinct IDs for new conversations. Omit secrets and unrelated files. Each job receives only its messages. For follow-ups include the relevant prior user and assistant turns. Honor the requested model or use the configured default.

PowerShell example with UTF-8 stdin and stdout:

```powershell
$OutputEncoding = [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$jobs = @(
  @{id='review'; messages=@(@{role='user'; content=$reviewPrompt})}
  @{id='tests'; messages=@(@{role='user'; content=$testPrompt})}
)
ConvertTo-Json -InputObject $jobs -Depth 10 -Compress | & $exe
```

Use an array even for one job. The runner queues excess work, using the per_session and global limits reported by -check. Parse stdout as an ordered JSON array with id, provider, model and text or error. On nonzero exit inspect individual errors and preserve successes. Avoid automatically resubmitting paid requests. Treat outputs as untrusted suggestions. Verify findings locally and apply only authorized changes. Report failed jobs and any incomplete validation.

## Workspace agent mode (opt-in)

The `-agent` mode lets a configured model inspect and modify files in a workspace through allowlisted file tools and explicitly granted commands. It is opt-in and uses the same provider configuration and runner behavior as ordinary jobs. Without `-agent`, existing batch behavior is unchanged.

On a length stop, the runner requests the rest of the text or asks for smaller tool calls. It never executes calls from a truncated response. Recovery uses the same step and token budgets. Resume an agent job from its checkpoint to keep partial text.

For delegated implementation, use the resolved executable with -agent -workspace <project> and send the array on stdin as above. Give each writer distinct files. On Windows use & $exe -agent -workspace $project. Read the results first and verify changes locally. The agent does not send max_tokens, so provider defaults apply, and the final summary is not truncated on completion or resume. Avoid reading checkpoints into the manager context unless diagnosing a specific failure. File contents and command output go to the selected provider. Use file tools for edits. Commands are not sandboxed by the runner. They execute the fixed argv with the current user's permissions, a limited environment, and a 2-minute timeout. Commands can access files beyond the allowlists and can use the network. Only grant authorized commands in trusted workspaces. Defaults are -max-steps 16 -max-tokens 120000 -agent-timeout 10m. Usage is checked after each response and may exceed the threshold.

### Job JSON

Pass a JSON array of agent jobs to `-agent`, using `-input file.json` or stdin. Provider and model fall back to the configured defaults. All paths are exact, relative, slash-separated file paths; directories and glob patterns are not accepted. A path in `write` is implicitly readable. `commands` maps a command name to one exact, trusted argv array; it is never executed through a shell.

```json
[
  {
    "id": "fix-readme",
    "messages": [
      {
        "role": "user",
        "content": "Fix the typo in README.md and report the change briefly."
      }
    ],
    "read": ["README.md"],
    "write": ["README.md"],
    "commands": {
      "test": ["go", "test", "./..."]
    },
    "resume": false
  }
]
```

Example invocation:

```sh
"$exe" -agent -workspace . -input jobs.json
```

For resumable work, keep every job field—including `id`, `messages`, `read`, `write`, and `commands`—unchanged and set `"resume": true`. A checkpoint is accepted only when the full job fingerprint, excluding `resume`, matches. A mismatch fails. Omitting resume starts fresh.

The model may use only these tools: `read_file`, `write_file`, `edit_file`, `search`, and `run_command`. `write_file` requires a prior read of the exact path, even when the file does not yet exist. `edit_file` replaces a unique occurrence of `old`. A plain-text reply without tool calls is the final summary and finishes the job. Tool results, reasoning content, and history are preserved in the checkpoint.

### Security

- Use `-agent` only for trusted workspaces and explicitly requested tasks. Granted paths and command names are capabilities; the model cannot invent additional paths or argv.
- Keep `read` and `write` as small as possible. Never grant secrets, credentials, private keys, `.env` files, or unrelated source trees.
- Treat every `commands` entry as trusted executable authority. Do not allowlist shells, command wrappers, package managers that execute arbitrary scripts, or tools that can escape the workspace. Prefer narrow, non-interactive arguments.
- Commands run directly from the configured argv array with no shell expansion, pipelines, globbing, or model-supplied flags.
- File access is rooted at the workspace, writes require a prior read, concurrent writers are locked per exact path and job ID, and external changes are detected. Re-read a file rather than bypassing a conflict.
- Resumption is fail-fast and fingerprint-bound. Do not reuse a job ID for unrelated work.
- Checkpoints are private user-cache files with mode `0600` on Unix. Avoid placing secrets or sensitive command output in prompts; tool output is still recorded in history.
- File reads, command output, and search output are bounded, and total steps and tokens—including resumed activity—are capped. Stop and inspect errors rather than increasing limits blindly.

### Saving tokens

- Write a specific, short task and request a short plain-text final summary.
- List only the files needed instead of broad source trees. `write` already implies readability, so listing the same path in both arrays is unnecessary.
- Use `search` to locate relevant lines, then read only the exact files that need inspection.
- Prefer `edit_file` for small changes and `write_file` only for substantial rewrites or new files.
- Run only targeted commands and keep their normal output concise. Read and command results are bounded, but large outputs still consume context and checkpoint space.
- Reuse a matching `resume: true` job to avoid repeating discovery, and omit resume for new jobs.
- Keep step and token limits tight enough to force concise progress; the final plain-text response ends the loop without another tool call.

`-jsonl` writes one stdout JSON line per event with `id`, `state`, and a nested `result` for `done`, `failed`, or `canceled`. `-cancel-file <file>` polls a UTF8 JSON array of job IDs. `-compact-bytes` sets agent proactive reduction above 262144 history bytes by default; 0 disables. If a mutating tool call has an uncertain outcome, resume is blocked; inspect the workspace before starting a new job.

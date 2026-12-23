---
name: opencode-go-runner
description: Use for Command Code GOAT or OpenCode Go model lists, API workers, mixed parallel reviews, or 오픈코드고 병렬 분석. Runs independent text requests from Codex on Windows, Linux and macOS without OpenCode CLI.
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
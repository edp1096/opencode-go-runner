# opencode-go-runner

Codex용 OpenCode Go 및 Command Code GOAT 병렬 API 호출기

## 설치 및 설정

| PowerShell | 동작 |
|---|---|
| `.\runner.exe -install-skill` | 초기화 및 Codex 스킬 등록. 설치 폴더 이동 후 재등록 |
| `.\runner.exe -init` | 등록 없이 실행 파일 옆에 `config.ini`와 `skill/` 생성 |
| `.\runner.exe -check` | API 호출 없이 로컬 설정과 키 등록 여부 확인 |
| `.\runner.exe -provider commandcode -models` | Command Code 모델 목록 조회 |

`config.ini`에서 사용할 서비스의 `key`에 API 키 입력. 키가 포함된 파일은 커밋 금지.

| 섹션 | 항목 | 기본값 |
|---|---|---|
| `[api]` | `provider` / `timeout_seconds` | `opencode` / 300초 |
| `[opencode]` | `model` | `kimi-k3` |
| `[commandcode]` | `model` | `deepseek/deepseek-v4.1-flash` |
| `[workers]` | `max_global` / `max_per_session` | 전체 12개 / 세션당 6개 |

## 작업 실행

| 모드 | PowerShell |
|---|---|
| 일반 호출 | `.\runner.exe -input jobs.json` |
| 파일 편집 및 명령 실행 | `.\runner.exe -agent -workspace . -input agents.json` |

**일반 호출** (`jobs.json`)

```json
[{
  "id": "translate",
  "messages": [{"role": "user", "content": "‘Build succeeded.’를 한국어로 번역"}]
}]
```

**파일 편집** (`agents.json`)

```json
[{
  "id": "update-docs",
  "messages": [{"role": "user", "content": "README.md 오탈자 수정"}],
  "write": ["README.md"]
}]
```

- 입력은 UTF-8 JSON 배열. 배열 내 `id` 중복 불가. 표준 입력은 `-input -`
- 서비스 우선순위는 작업별 `provider` → `-provider` → `config.ini`의 `[api] provider` 순
- `model` 생략 시 선택한 서비스의 기본 모델 사용
- 출력은 입력 순서의 JSON 배열. 성공 시 `text`, 실패 시 `error`
- `-jsonl`은 일반 호출과 에이전트 모드 모두에 적용. 한 줄마다 `id`, `state`, 종료 이벤트에만 `result`를 포함한 JSON 이벤트 출력. 상태는 `queued`, `running`, `model`, `tools`, `retrying`, `compacting`, `done`, `failed`, `canceled`
- `-cancel-file <path>`는 150 ms마다 UTF-8 JSON 문자열 배열(예: `["translate","update-docs"]`)을 읽어 해당 작업 ID 취소

## 에이전트 도구

`read`와 `write`에는 작업공간 기준 상대 파일 경로만 지정 (`/` 구분, 글롭·디렉터리 불가). `write`는 읽기 권한 포함.

| 도구 | 동작 및 한도 |
|---|---|
| `read_file(path)` | 허용 파일 읽기. 파일당 최대 64 KiB |
| `write_file(path, content)` | 파일 생성 또는 덮어쓰기. 최대 64 KiB |
| `edit_file(path, old, new)` | `old`가 한 번만 일치할 때 치환. 결과 최대 64 KiB |
| `search(query)` | 허용 파일에서 문자열 검색. 결과 최대 16 KiB |
| `run_command(name)` | `commands`에 등록한 명령과 고정 인자 실행. 최대 2분, 출력 합계 16 KiB |

- 한 턴당 도구 호출 최대 8회. 쓰기 전 `read_file` 호출 필수 (새 파일 포함)
- 같은 작업공간에서 작업 ID 또는 쓰기 경로가 겹치면 동시 실행 거부. Windows 잠금은 로그인 세션 단위
- **외부 전송** — 대화 이력, 파일 내용, 검색 결과, 명령 출력이 선택한 서비스로 전송됨
- **명령 실행** — OS 격리 없이 현재 사용자 권한으로 실행. 허용 경로 밖의 파일과 네트워크에 접근 가능

## 실행 한도 및 재개

| 옵션 | 기본값 | 적용 범위 |
|---|---:|---|
| `-max-steps` | 16 | 작업당 누적 단계 (재개 포함) |
| `-max-tokens` | 120,000 | 작업당 누적 토큰 (재개 포함) |
| `-agent-timeout` | `10m` | 작업별 실행 시간 |
| `-compact-bytes` | 262,144 | 에이전트 도구 결과 축소 기준. 0은 비활성화 |

- 요청별 `max_tokens` 미지정. 서비스 기본값 적용. 응답 후 누적 예산 초과 시 작업 실패
- 모델 재시도와 모든 도구 호출은 기존 누적 단계·토큰 예산을 공유
- `finish_reason: length` 수신 시 텍스트 이어쓰기 자동 요청. 일반 호출도 복구 시 `-max-steps`, `-max-tokens` 적용
- 에이전트는 잘린 도구 호출을 실행하지 않고 분할 요청. 컨텍스트 초과 시 이전 도구 결과 축소 후 재시도
- `-compact-bytes`를 넘으면 최신 도구 호출 묶음을 보존하고 이전 결과를 절반 목표로 축소
- 에이전트 재개 시 저장된 부분 응답과 누적 사용량 유지
- 에이전트는 도구 호출별 저널을 저장. 변경 도구는 실행 전 미확정 호출로 기록하고 호출 후 결과와 파일 버전 저장
- 결과가 불확실한 변경 호출은 재실행하지 않고 작업 중단. 이전 완료 결과와 충돌하면 거부
- 도구 호출 ID와 완료 결과는 재개 또는 같은 작업 내에서만 재사용하며 새 실행에서는 재사용하지 않음
- 체크포인트는 사용자 캐시에 평문 JSON으로 저장. 경로는 결과의 `log` 필드에 표시
- 재개 시 같은 작업공간과 작업 정의를 유지하고 `"resume": true` 추가. 완료된 작업은 저장된 요약을 그대로 반환
- 중단 시 파일 변경 유지

## TODO

- Windows, Linux, macOS용 선택적 명령 격리와 진단 기능

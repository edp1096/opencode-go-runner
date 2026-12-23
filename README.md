Codex용 OpenCode Go API 호출기

## 실행

실행 파일 하나를 원하는 폴더에 저장. Windows 기준:

```sh
.\runner -init           # config.ini, skill 생성
.\runner -install-skill  # 초기화 + Codex 전역 등록 (이동 후 재실행)
.\runner -models         # 모델 목록
.\runner -check          # 설정 확인
```

## config.ini

* `[api]` → `provider = opencode` 또는 `commandcode`
* `[opencode]`, `[commandcode]` → `key`, `model`
* `[workers]` → 전체 12개, 세션당 6개

`config.ini` api카는 관리 주의.

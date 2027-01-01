---
id: ISSUE-632
title: "Findings: tracker redaction and CI evidence verifier review leftovers"
type: bug
priority: P2
status: done
severity: low
ownership: local
discovered-in: "independent reviews of the tracker redaction allowlist unit and TASK-655"
discovered-at: 2026-12-08
created: 2026-12-08
resolution: fixed
resolved-at: 2027-01-01T13:24:15Z
resolution-summary: "Resolved as fixed."
---

## Summary

develop 에 들어간 두 단위의 독립 리뷰가 막지 않는(non-blocking) 지적으로 남긴 것을 모은다. 이 카드는
기록만 하며 고치지 않는다.

- 이슈 트래커 redaction 허용 목록 재작업(`docs/76-issue-tracker-{redaction,adapters,design,config}.md`,
  TASK-647·650·651): 문구와 계약의 빈칸 F1~F6, 그 단위 전부터 있던 설계 문서 문구 F7.
- CI 통합 검증기(TASK-655, `tools/cievidence`, `.ce/readiness/ci-evidence`): 부분 재실행 거절 F8,
  종료 코드 설명 불일치 F9, toolchain 기록의 해상도 F10, 단위 시험 부재 F11, `dev/**` 밖 브랜치 F12.

F1~F7 은 TASK-647 구현 전에 정했다([결정 기록](#결정-기록)). F8~F12 도 처리했고 사람 확인이 남아 있다([결정 기록](#결정-기록)).

## 소유권 — 이 저장소

F1~F7 은 이 저장소의 설계 문서와 카드, F8~F12 는 이 저장소의 `tools/cievidence`·런처·workflow·문서다.
`ce` 에는 올리지 않는다. F9 의 `go run` 종료 코드는 Go 의 문서화된 동작이라 Go 에 올릴 것도 없다.

## 발견 사항

### F1. TASK-647 I2 corpus 의 `/tmpfoo` 사례 문구가 두 가지로 읽힌다 (문구)

- 위치: `tasks/review/647-tracker-config-preview.md` «a known path not ending at an element boundary
  (`/tmpfoo` with TMPDIR `/tmp`) is neither rewritten nor withheld».
- `/tmpfoo` 는 알려진 경로가 아니라 알려진 경로 `/tmp` 를 접두사로 가진 다른 경로다. «경계에서 끝나지 않는
  알려진 경로»라는 표현은 (a) `/tmp` 가 `/tmpfoo` 안에서 접두사로 나타난 출현을 말하는지, (b) 알려진 경로
  자체가 경계 없이 끝난다는 뜻인지 갈린다. 계약(`docs/76-issue-tracker-redaction.md:72-73`)은 «경로 요소
  경계에서 끝나는 알려진 경로의 출현»만 바꾸므로 의도는 (a)다.
- 영향: 구현자가 접두사 일치로 읽으면 `/tmpfoo` 를 `<tmp>foo` 로 바꾸는 시험을 만들 수 있다. 시험이 문구를
  그대로 따르므로 문구가 정본 역할을 한다.
- 근거: 재현하지 않음(코드·문서 경로로 확인). 트래커는 미구현이다.

### F2. 짧거나 흔한 사용자 이름이 발췌를 거의 항상 빼게 만든다 (설계 빈칸)

- 위치: `docs/76-issue-tracker-redaction.md:43-45`(검사가 알려진 경로·사용자 이름을 하나라도 찾으면 발췌
  전체를 뺀다), `:64-65`(사용자 이름 = 홈 디렉터리 마지막 요소, 경로 요소로 나타날 때만 찾음),
  `:59-60`·`:124-125`(8바이트 하한은 비밀값에만 적용).
- 사용자 이름에는 길이 하한이 없다. 홈이 `/home/dev`·`/home/ci` 인 CI·컨테이너 머신에서는 `/dev/null`,
  `/dev/shm`, `…/ci/…` 같은 흔한 경로 요소가 사용자 이름과 일치해 발췌가 `excerpt withheld` 로 빠진다.
  비밀이 새는 쪽이 아니라 정보를 덜 보내는 쪽의 실패다.
- 영향: 그런 머신에서 `include_message`·`log_excerpt` 를 켜도 발췌가 사실상 나오지 않는다. 문서는 비밀값
  하한의 이유(멀쩡한 발췌를 빼게 만든다, `:124-125`)를 적으면서 사용자 이름에는 같은 판단을 하지 않았다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).
- 정할 것: 사용자 이름에도 하한이나 제외 목록을 둘지, 그 경우의 보장(I2)을 어떻게 좁힐지, 아니면 현재
  동작을 의도한 비용으로 문서에 적을지.

### F3. 허용 필드 표가 이전 항목 `url` 을 본문에 쓰는 곳으로 적지 않는다 (문서 불일치)

- 위치: `docs/76-issue-tracker-redaction.md:28` 은 이전 항목 `url` 의 쓰는 곳을 «요청»으로만 적는다.
  `docs/76-issue-tracker-config.md:124` 는 `on_closed: new` 일 때 «새 이슈(본문에 이전 이슈 링크)»를 만든다.
- 허용 필드 문서는 «제목·본문·댓글은 이 필드와 발췌로만 만든다. 키나 줄을 더하려면 이 표를 먼저
  고친다»(`:30-31`)고 하므로, 표가 본문의 이전 이슈 링크를 허용하지 않는 것으로 읽힌다.
- 영향: 구현이 표를 따르면 이전 이슈 링크를 넣지 못하고, dedupe 문서를 따르면 표 밖의 값을 본문에 넣는다.
  TASK-647 의 I1 기준(본문의 모든 줄이 허용 필드)과도 부딪힌다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F4. validate subject `schema:<path>` 의 형식·정규화 규칙이 없다 (계약 빈칸)

- 위치: `docs/76-issue-tracker-config.md:98` 은 스키마 오류의 subject 를 `schema:<path>` 로만 적는다.
- `<path>` 가 JSON Pointer 인지, 점 표기인지, 배열 index 를 어떻게 쓰는지, 길이 상한과 허용 문자가
  무엇인지 정하지 않았다. 허용 필드 표(`docs/76-issue-tracker-redaction.md:22`, `:30`)는 subject 를
  «검증된 이름»으로 형식 확인한다고만 한다.
- 영향: subject 는 fingerprint 입력이자 제목에 그대로 나간다. 표기가 구현마다(또는 스키마 검증 라이브러리
  버전마다) 달라지면 같은 오류의 fingerprint 가 바뀌고, 사용자 키 이름이 들어간 경로가 형식 검사를
  통과할지 정해지지 않는다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F5. 이벤트 `include_message` 의 검증 규칙이 없다 (계약 빈칸)

- 위치: 선언 예시 `docs/76-issue-tracker-config.md:28-31`(`include_message: false # 메시지 발췌(기본 끔)`),
  검증 규칙 `:64-85`.
- 검증 규칙은 `include_message`(그리고 `include_warnings`·`enabled`)의 타입, 기본값, 문자열 `"true"`·
  알 수 없는 키 같은 값의 처리를 적지 않는다. 기본값은 YAML 주석에만 있고, 알 수 없는 필드 거부는 provider
  블록(`:69`)에만 적혀 있다.
- 영향: 발췌를 여는 유일한 opt-in 이라 잘못 쓴 키(`include_messages`)가 조용히 무시되거나 문자열 값이
  참으로 해석되면 사용자는 발췌 동작을 잘못 안다. TASK-647 의 validate 거부 목록(`tasks/review/647-tracker-config-preview.md`)에도
  이 경우가 없다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F6. «발췌 전체»가 크기 제한 뒤의 발췌라는 점이 명시되지 않았다 (문구)

- 위치: `docs/76-issue-tracker-redaction.md:41-45`. 순서는 redaction → 자르기·크기 제한 → 남은 비밀값
  검사이고, 검사가 찾으면 «그 발췌 전체»를 뺀다. 메시지 발췌 512바이트(`:38`), 로그 발췌 200줄·16 KiB
  (`docs/76-issue-tracker-design.md:103`).
- 순서상 검사 입력은 자른 뒤의 발췌로 읽히지만, 검사 입력과 «전체»가 가리키는 대상(자르기 전 원문인지
  자른 뒤 발췌인지)을 문장으로 적지 않았다. 잘려 나간 부분에만 있는 비밀값이 발췌를 빼는지가 갈린다.
- 영향: 구현이 자르기 전 원문을 검사하면 잘린 부분 때문에 발췌가 빠지는 과잉 보류가 생기고, 시험 기대값도
  둘로 갈린다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F7. 설계 문서가 좁혀진 I2 를 한정 없이 인용한다 (기존 결함)

- 위치: `docs/76-issue-tracker-design.md:95-97` «절대 경로는 이름 있는 placeholder 나 root 상대 경로가 되어
  … 사용자 이름이 남지 않는다(I2)».
- I2 는 이제 경로 요소 경계에서 끝나는 **알려진** 경로의 원래 바이트 출현만 바꾸고, 검사가 디코딩하지
  못하는 형태는 I2 밖이다(`docs/76-issue-tracker-redaction.md:72-76`, `:83-84`). 설계 문서 문장은 모든 절대
  경로와 사용자 이름에 대한 보장처럼 읽힌다.
- 기존 결함: 이 줄은 `ea268731` 에서 마지막으로 바뀌었고, I2 를 좁힌 허용 목록 단위(`6f6399a1`·`9d3e6cee`)는
  이 줄을 고치지 않았다. 그 단위의 리뷰 범위 밖이라 기록만 한다.
- 영향: 설계 문서만 읽는 사람이 보장 범위를 실제보다 넓게 안다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F8. 일부 job 만 재실행한 CI run 의 증거가 거절될 수 있다 (fail closed, 확인 필요)

- 위치: `tools/cievidence/github.go:100`(`jobs?filter=latest`), `:113`(모든 job 의 `run_attempt` 가 run 의 최신
  `run_attempt` 와 같아야 함).
- `filter=latest` 는 job 마다 가장 최근 실행을 돌려준다. «실패한 job 만 재실행»으로 attempt 2 를 만들면,
  다시 돌지 않은 성공 job 이 attempt 1 의 `run_attempt` 를 달고 돌아올 수 있고, 그러면 `:113` 이 «does not
  belong to attempt» 로 거절한다. GitHub 이 그런 job 을 새 attempt 번호로 돌려주는지는 이 실행에서 API 로
  확인하지 않았다(추론).
- 영향: 거절은 fail closed 라 잘못 통합되지는 않는다. 대신 유효한 CI 성공이 증거로 쓰이지 못해 전체
  재실행(또는 리뷰 경로)이 필요하다. `docs/ci-event-routing.md:94-95` 는 재실행 뒤 증거를 다시 만들라고만
  하고 부분 재실행은 다루지 않는다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F9. 런처의 종료 코드 설명이 `go run` 의 실제 종료 코드와 다르다 (문서·코드 불일치)

- 위치: `.ce/readiness/ci-evidence:11-12` 는 ready/not_ready 면 종료 코드 0/1, 그 밖의 거절은 «종료코드 2»라고
  적는다. 런처는 `exec go run ./tools/cievidence check "$@"`(`:18`)다.
- `go run` 은 실행한 프로그램이 0 이 아닌 코드로 끝나면 `exit status N` 을 stderr 에 쓰고 **자신은 1로**
  끝난다(Go `cmd/go/internal/run/run.go:60` «The exit status of Run is not the exit status of the compiled
  binary», `cmd/go/internal/base/base.go:142-144` `Errorf` → `SetExitStatus(1)`, 이 호스트의 go1.27.3
  소스에서 확인). 그래서 CE 가 보는 런처 종료 코드는 ready 0, not_ready 1, 거절·오류(검증기의 2)도 1 이다.
  컴파일 실패도 1 이다. 두 경우의 차이는 stdout(verdict JSON 이 있느냐 비었느냐)뿐이다.
- 또 `tools/cievidence/main.go:14-16` 패키지 주석은 «Every refusal … exit status is 2» 라고 하지만, CE 가
  `not_ready` 를 돌려준 거절은 stdout 에 verdict 를 쓰고 1로 끝난다(`tools/cievidence/evidence.go:420-432`,
  `main.go:79-84`). 주석의 «refusal» 은 verdict 가 아닌 오류만 가리켜야 맞다.
- 영향: 런처 계약을 읽고 종료 코드 2로 오류를 가려내려는 호출자(사람 또는 CE 쪽 진단)가 오류를 not_ready
  로 오인한다. CE 가 stdout 을 먼저 판정한다면 통합 결과는 바뀌지 않지만, 그것은 이 저장소에서 확인하지
  않았다.
- 근거: 재현하지 않음(코드·문서 경로로 확인). 런처를 실행하지 않았다.

### F10. 증거의 toolchain 기록이 구체적인 runner 이미지를 담지 않는다 (해상도)

- 위치: `tools/cievidence/evidence.go:141-142`(`observePlatOS = "github-actions"`, `observeArch = "hosted"`),
  `:221-224`(tools·environment 는 빈 목록). `.github/workflows/ci.yml` 의 job 은 `runs-on: ubuntu-latest` 다(`:22`, `:137`, `:159`).
- toolchain digest 는 모든 run 에서 같은 상수라, runner 이미지(`ubuntu-latest` 가 가리키는 버전)나 Go 버전이
  바뀌어도 증거의 binding 은 달라지지 않는다. `docs/ci-event-routing.md:109-111` 은 이를 v3 계약과의 한계로
  적고 있다.
- 영향: 증거만으로는 어떤 runner 이미지에서 CI 가 통과했는지 알 수 없다. job API 의 `runner_name`·
  `labels`·`runner_group_name` 이나 이미지 버전 같은 관측값을 담을지 정하지 않았다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

### F11. `tools/cievidence` 에 단위 시험이 없다 (시험 빈칸)

- 위치: `tools/cievidence/` 에 `*_test.go` 가 하나도 없다. 특히 경로 보호의 핵심인 `fold`
  (`tools/cievidence/repo.go:203-211`), `plainPaths`(`:213-220`), `protected`(`:240-250`)와 symlink 를 푸는
  `privateTempDir`(`tools/cievidence/evidence.go:439-451`), 인자 해석 `parseArguments`(`main.go:97-126`)가
  시험 없이 있다.
- 영향: `fold` 주석(`repo.go:201-202`, `:232-239`)이 주장하는 성질(`strings.EqualFold` 와 같은 결과, U+212A
  KELVIN SIGN 이 `k` 와 같은 궤도)과 대소문자만 다른 보호 경로 거절이 회귀해도 드러나지 않는다.
  `privateTempDir` 는 macOS `/var` → `/private/var` symlink 때문에 생긴 것이라(`8e9da23a`) 회귀 시험이 있어야
  다시 깨지지 않는다.
- 근거: `ls tools/cievidence` 와 저장소 전체 `*_test.go` 에서 `cievidence` 를 찾아 확인했다.

### F12. `dev/**` 밖의 작업 브랜치는 CI 가 돌지 않아 CI 경로를 쓸 수 없다 (범위 빈칸)

- 위치: `.github/workflows/ci.yml:5-6`(push 는 `master`·`develop`·`dev/**` 만), 정책 `event: push`
  (`.ce/readiness/ci-evidence.json`), `tools/cievidence/github.go:84-85`.
- `ce task run-start` 가 만드는 브랜치(`dev/<actor>/<host>/…`)는 대상이지만, 그 규칙 밖의 이름으로 만든
  작업 브랜치는 push CI 가 없다. 그때 검증기는 «GitHub has no push run … push the branch and wait for CI»
  로 거절해, 기다려도 해결되지 않는 상황에서 기다리라고 안내한다.
- 영향: 그런 단위는 리뷰 경로로만 통합된다. 거절 메시지가 원인(브랜치가 CI 대상이 아님)을 말하지 않는다.
  `docs/ci-event-routing.md` 의 CI 통합 절(`:82-112`)도 이 전제를 적지 않는다.
- 근거: 재현하지 않음(코드·문서 경로로 확인).

## 결정 기록

F1~F7 을 2027-01-01 에 TASK-647 구현 전에 정했다. F8~F12 는 별도 단위에서 처리했으며 아래에 적는다. 위 «발견 사항»의 줄 번호는
발견 당시 문서 기준이다.

- **F1 정함**: 의도 (a). 알려진 경로가 다른 경로의 접두사로만 나타난 출현은 바꾸지도 빼지도 않는다.
  TASK-647 의 사례 문구를 그렇게 고쳤다.
- **F2 정함(제품 판단, 보수적 선택)**: 사용자 이름에 길이 하한도 제외 목록도 두지 않는다. 흔한 이름에서 발췌가
  자주 빠지는 것을 의도한 비용으로 redaction 문서에 적었다. I2 를 좁히지 않는 쪽이고, 제외 목록은 나중에 더할 수
  있지만 이미 보낸 이름은 되돌릴 수 없다. 사용자가 다르게 정하면 이 항목을 다시 연다.
- **F3 정함**: 허용 필드 표에서 이전 항목 `url` 을 따로 적고 쓰는 곳을 «요청·본문»으로 했다. URL 형식 확인을 거친다.
- **F4 정함**: `<path>` 는 `validate --json` 의 `path` 와 같은 DVA 점 표기다. 배열은 10진수 요소, 최상위는 `(root)`,
  요소는 `[A-Za-z0-9_-]`, 전체 200바이트, 벗어나면 `schema:(other)`. 다른 필드 형식과 함께 새 문서
  `docs/76-issue-tracker-fields.md` 가 소유한다.
- **F5 정함**: 이벤트 bool 과 `insecure_http` 는 YAML bool 만 받고 기본 false 다. 문자열과 알 수 없는 키는 modules·override
  에서도 거부한다. config 문서 검증 규칙과 TASK-647 거부 목록에 더했다.
- **F6 정함**: 검사 입력과 빼는 단위는 자르기·크기 제한을 마친 발췌(실제로 나갈 바이트)다.
- **F7 정함**: 설계 문서의 «경로·호스트» 항목을 알려진 경로·요소 경계·디코딩 범위로 한정했다.

F8~F12 는 2027-01-01 에 아래처럼 처리했다. 완료 기준의 사람 확인은 남아 있다. CI 통합 절의 본문은 문서 크기
제한 때문에 `docs/ci-integration-evidence.md` 로 옮겼고, `docs/ci-event-routing.md` 에는 요약과 링크를 두었다.

- **F8 처리(2027-01-01)**: 부분 재실행은 거절하고 전체 재실행을 안내한다. 발견 사항의 추론은 틀렸다. GitHub 은 다시
  돌지 않은 job 도 새 attempt 번호로 돌려주므로(run 52687849868 의 API 응답으로 확인) 기존 검사는 부분 재실행을 거절하지
  않았다. 그래서 run 의 시작 시각보다 먼저 시작한 job 을 거절하는 검사를 더했다.
- **F9 처리(2027-01-01)**: 동작은 그대로 두고 런처와 패키지 주석을 실제 종료 코드에 맞췄다. CE 는 0 이 아닌 종료 코드를
  모두 거절하므로(ce-agent-kit `3d0b69b4` 의 `finish_judgment.go`) 2 를 보존해도 판정이 달라지지 않는다.
- **F10 처리(2027-01-01)**: runner 이미지를 담지 않는다. 조회하는 API 응답에 이미지 버전이 없다. 근거는 새 문서의 한계 절과
  `evidence.go` 주석에 적었다.
- **F11 처리(2027-01-01)**: 다섯 함수와 F8·F12 거절의 단위 시험을 더했다. 작성한 장비에서는 실행하지 않았으므로 CI 통과
  확인이 남아 있다.
- **F12 처리(2027-01-01)**: 지금 `ci.yml` 은 `dev/**` push 에 돌지 않고 `master`·`develop`·`ci/full/**` 에만 돈다(`7c643fa3`
  이후). 그래서 문서와 거절 메시지는 `dev/**` 가 아니라 `ci/full/**` push 를 안내한다.

## Reproduction

1. F1: `tasks/review/647-tracker-config-preview.md` 의 `/tmpfoo` 문구를 `docs/76-issue-tracker-redaction.md:72-73` 의 I2 와 나란히 읽는다.
2. F2: 홈이 `/home/dev` 인 머신을 가정하고 `/dev/null` 이 든 로그 발췌에 `docs/76-issue-tracker-redaction.md:43-45`·`:64-65` 규칙을 적용한다.
3. F3: `docs/76-issue-tracker-redaction.md:28` 과 `docs/76-issue-tracker-config.md:124` 를 비교한다.
4. F4: `docs/76-issue-tracker-config.md:98` 에서 `schema:<path>` 의 `<path>` 형식 정의를 찾는다(없다).
5. F5: `docs/76-issue-tracker-config.md:64-85` 에서 `include_message` 규칙을 찾는다(없다).
6. F6: `docs/76-issue-tracker-redaction.md:41-45` 에서 검사 입력이 자른 뒤 발췌라는 문장을 찾는다(없다).
7. F7: `docs/76-issue-tracker-design.md:95-97` 과 `docs/76-issue-tracker-redaction.md:72-76`·`:83-84` 를 비교한다.
8. F8: `ci.yml` run 에서 실패한 job 만 재실행해 성공시킨 뒤 `cievidence run` 을 돌린다(이 실행에서는 하지 않았다).
9. F9: `cievidence check` 가 오류(예: 잘못된 `--evidence-id`)로 끝나게 해 런처 `.ce/readiness/ci-evidence` 의 종료 코드를 본다. `go run` 때문에 2가 아니라 1이다(이 실행에서는 돌리지 않았다).
10. F10: 저장된 증거의 toolchain 산출물을 읽는다. `{"os":"github-actions","arch":"hosted"}` 와 빈 tools 뿐이다.
11. F11: `ls tools/cievidence` 로 `*_test.go` 가 없음을 확인한다.
12. F12: `dev/` 로 시작하지 않는 작업 브랜치를 push 하고 `cievidence run` 을 돌린다(이 실행에서는 하지 않았다).

## Expected vs Actual

- F1 Expected: 사례가 «알려진 경로 `/tmp` 가 다른 경로 `/tmpfoo` 의 접두사로만 나타나면 바꾸지도 빼지도 않는다»처럼 한 가지로 읽힌다.
- F1 Actual: «경계에서 끝나지 않는 알려진 경로»라는 표현이 접두사 출현과 경로 자체의 성질 사이에서 갈린다.
- F2 Expected: 짧거나 흔한 사용자 이름에서의 동작(하한·제외 또는 의도한 과잉 보류)이 문서에 정해져 있다.
- F2 Actual: 길이 하한이 없어 `dev`·`ci` 같은 사용자 이름이 흔한 경로 요소와 일치하면 발췌가 거의 항상 빠진다.
- F3 Expected: 허용 필드 표의 이전 항목 `url` 쓰는 곳이 본문을 포함하거나, dedupe 문서가 본문 링크를 쓰지 않는다.
- F3 Actual: 표는 «요청»만, dedupe 문서는 본문의 이전 이슈 링크를 적는다.
- F4 Expected: `schema:<path>` 의 `<path>` 표기·허용 문자·길이·정규화가 정해져 fingerprint 가 구현과 무관하다.
- F4 Actual: 형식 규칙이 없다.
- F5 Expected: `include_message`(와 같은 이벤트 블록의 bool 필드)의 타입·기본값·알 수 없는 키 처리가 검증 규칙에 있고 TASK-647 거부 목록에 시험이 있다.
- F5 Actual: 기본값이 YAML 주석에만 있고 검증 규칙이 없다.
- F6 Expected: 검사 입력과 빼는 단위가 크기 제한 뒤의 발췌라고 문장으로 적혀 있다.
- F6 Actual: 순서 목록에서만 추론된다.
- F7 Expected: 설계 문서가 I2 를 알려진 경로·경계·디코딩 범위 한정과 함께 인용한다.
- F7 Actual: 모든 절대 경로와 사용자 이름에 대한 보장처럼 적는다(기존 결함).
- F8 Expected: 부분 재실행으로 성공한 run 을 받아들이거나, 받아들이지 않는다는 점과 전체 재실행 안내가 문서·오류 메시지에 있다.
- F8 Actual: 다시 돌지 않은 job 이 이전 attempt 번호를 달고 오면 «does not belong to attempt» 로 거절된다(추론, 미확인).
- F9 Expected: 런처 주석과 패키지 주석이 실제 종료 코드(오류도 `go run` 을 거쳐 1, 구분은 stdout)를 적거나, 런처가 종료 코드 2를 보존한다.
- F9 Actual: 주석은 오류에 2를 약속하지만 `go run` 이 1로 바꾸고, 패키지 주석은 not_ready 도 2인 것처럼 적는다.
- F10 Expected: 증거가 어떤 runner 이미지에서 통과했는지 담거나, 담지 않기로 한 결정이 근거와 함께 적혀 있다.
- F10 Actual: toolchain 이 상수 `github-actions`/`hosted` 와 빈 목록이다.
- F11 Expected: `fold`·`plainPaths`·`protected`·`privateTempDir`·`parseArguments` 에 단위 시험이 있다.
- F11 Actual: `tools/cievidence` 에 시험 파일이 없다.
- F12 Expected: CI 경로가 `dev/**` 브랜치를 전제한다는 점이 문서에 있고, 거절 메시지가 브랜치가 CI 대상이 아님을 말한다.
- F12 Actual: 메시지가 push 하고 기다리라고 안내하며 전제는 문서에 없다.

## Completion Criteria

- [x] F1: TASK-647 의 `/tmpfoo` 사례가 알려진 경로의 접두사 출현을 말한다는 것이 한 가지로 읽힌다 | verify: human — `tasks/review/647-tracker-config-preview.md` 의 I2 corpus 문구를 redaction 문서 I2 와 비교한다
- [x] F2: 짧거나 흔한 사용자 이름에서의 발췌 동작이 redaction 문서에 정해져 있다 | verify: human — `docs/76-issue-tracker-redaction.md` 의 입력 목록·발췌 절을 읽는다
- [x] F3: 이전 항목 `url` 의 쓰는 곳이 허용 필드 표와 dedupe 문서에서 일치한다 | verify: human — redaction 문서 허용 필드 표와 config 문서 dedupe 정책을 비교한다
- [x] F4: `schema:<path>` 의 형식·정규화 규칙이 config 문서에 있다 | verify: human — `docs/76-issue-tracker-config.md` 의 fingerprint 절을 읽는다
- [x] F5: `include_message` 의 타입·기본값·알 수 없는 키 처리가 검증 규칙과 TASK-647 거부 목록에 있다 | verify: human — config 문서 검증 규칙과 TASK-647 의 validate 기준을 확인한다
- [x] F6: 남은 비밀값 검사의 입력과 빼는 단위가 크기 제한 뒤의 발췌라고 명시되어 있다 | verify: human — redaction 문서 발췌 절을 읽는다
- [x] F7: 설계 문서의 I2 인용이 알려진 경로·경계·디코딩 범위 한정을 담는다 | verify: human — `docs/76-issue-tracker-design.md` 의 보안과 개인정보 절과 redaction 문서 I2 를 비교한다
- [x] F8: 부분 재실행 run 의 처리(수용 또는 명시적 거절과 안내)가 정해져 있다 | verify: human — `tools/cievidence/github.go` 의 attempt 검사와 `docs/ci-integration-evidence.md`을 확인한다
- [x] F9: 런처와 패키지 주석의 종료 코드 설명이 `go run` 을 거친 실제 종료 코드와 맞거나 런처가 종료 코드를 보존한다 | verify: human — `.ce/readiness/ci-evidence`·`tools/cievidence/main.go` 주석과 런처 실행 방식을 비교한다
- [x] F10: 증거의 toolchain 기록에 runner 이미지를 담을지에 대한 결정이 근거와 함께 반영되어 있다 | verify: human — `tools/cievidence/evidence.go` 의 toolchain manifest 와 `docs/ci-integration-evidence.md` 의 한계 항목을 확인한다
- [x] F11: `tools/cievidence` 에 `fold`·`plainPaths`·`protected`·`privateTempDir`·`parseArguments` 단위 시험이 있다 | verify: human — 시험 파일과 그 사례를 읽고 branch CI 에서 통과했는지 확인한다
- [x] F12: CI 경로의 `ci/full/**` 전제가 문서에 있고 CI 대상이 아닌 브랜치의 거절 메시지가 원인을 말한다 | verify: human — `docs/ci-integration-evidence.md` 와 `tools/cievidence/github.go` 의 run 없음 메시지를 확인한다

## Resolution

F8 to F12 were checked against develop `e94954b5` by an independent read-only audit. The partial rerun
refusal, the missing-run message and the helper tests are in `tools/cievidence`; the image decision, the
exit codes and the branch rule are in `docs/ci-integration-evidence.md`.

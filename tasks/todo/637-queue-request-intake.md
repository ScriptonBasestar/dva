---
id: TASK-637
title: "ci: accept queued run requests with dva ci --queue and list them"
type: feature
priority: P1
effort: M
exec-tier: strong
status: todo
created: 2026-12-05
depends-on: []
---

## Summary

[TASK-635](635-queued-run-requests.md) 의 1단계다. 비동기 입구 `dva ci <profile> --queue` 가 어떤 프로필
단계도 시작하지 않고 요청 레코드를 쓰거나 이미 있는 요청·결과를 돌려주고 곧바로 끝나게 한다. 예약 이름
`queue`(«이름과 자리»), 입구의 플래그·거절 순서와 기다림 끝의 넘김(«입구»), 요청 레코드와 중복 열쇠·
`env_file` 판정(«요청 레코드»), 요청 상태와 중복(«요청 상태와 중복»), 조회 `dva ci queue list`·`show`
(«조회»)를 더한다. 다른 단계 카드에 기대지 않는다. drain(TASK-639)이 이 레코드를 읽어 실행한다.

구현·리뷰 capability grade: 둘 다 `strong`.

이 카드는 TASK-635 의 본문을 단계로 나눈 것이다. 사용자 결정, 이름, 636 file:line 의 기준 커밋과 «636 이
내보낸 것» 은 TASK-635 에 있다. 본문의 «…» 는 절 이름이고, 이 카드에 없는 절은 TASK-635 의 «단계 카드»
표에서 찾는다. 번호만 쓴 단계(1–6, 4.0–4.4)는 «drain 한 번»(TASK-639)의 단계다. 본문의 «이 카드» 는
TASK-635 묶음 전체를 뜻한다.

### 이름과 자리

- 요청 입구는 사용자 결정대로 `dva ci` 의 `--queue` 다. 조회·창 질의·drain 도 `dva ci` 아래 한 묶음
  `dva ci queue` 에 둔다. 까닭은 셋이다.
  - 요청이 만드는 것은 CI 프로필 실행과 그 CI 영수증이다. 같은 성격의 읽기 전용 조회(`dva ci status`·
    `logs`·`history`)가 `dva ci` 아래 있고, ADR-0013 9절의 가드 예외 목록도 그 이름들이다.
  - `dva resource` 의 하위 명령(`run`·`status`·`recover`, `internal/cli/resource.go:315`)은 프로필과 무관한
    lease·claim 을 다룬다.
  - `dva ci` 의 하위 명령 이름은 프로필 이름을 가린다. 그래서 설정이 그 이름을 예약한다
    (`internal/config/ci.go:103`·`:175` 의 `status`·`logs`). 하위 명령을 넷 더하면 예약 이름이 넷 늘지만,
    묶음 하나면 `queue` 하나만 는다. `queue` 를 `internal/config/ci.go:103`(`ResolveCIProfile`)의
    `status`·`logs` 옆에 더하고, 같은 검사를 하는 `:175`(`validateCIProfile`)에도 더한다. 프로필 이름
    `queue` 를 쓰던 `dva.yml` 은 검증 오류가 되므로 호환을 깨는 변경이다. CHANGELOG `[Unreleased]` 의
    `### Changed` 에 `**Breaking.**` 으로 시작하는 항목(기존 표기, `CHANGELOG.md` 의 0.1.x 절)으로
    적고, 그 줄에 프로필 이름 `queue` 를 적어 이름을 바꾸라고 안내한다.
- 목록과 조회를 `status` 라 부르지 않는다. `dva ci status`(`internal/cli/ci.go:230`)와 `dva resource
  status`(`internal/cli/resource.go:293`)는 이미 인자 없는 읽기 전용 명령으로 가드가 허용한다. 같은 이름에
  다른 뜻을 얹지 않는다.
- 둘째 기다림 명령(`dva resource wait <id>`, `dva ci queue wait <요청 ID>` 등)은 두지 않는다. ADR-0013 9절이
  «기다리는 다른 명령(예: 요청 ID 로 기다리기)은 두지 않는다» 고 정했다. 결과가 그 자리에서 필요하면
  `--queue --wait` 를 쓰고, 나중 세션은 `dva ci queue show <요청 ID>` 로 확인한다. `show` 는 한 번 읽고
  끝나며 기다리지 않는다. `--queue --wait` 는 살아 있는 root 에서 열쇠를 다시 만들므로 회수된 작업 트리의
  요청을 찾지 못한다. 그래서 요청 ID 조회는 따로 있어야 한다.
- 가드(devenv TASK-215 범위 3)가 고정 꼴로 허용할 이름은 `dva ci … --queue`(`--wait` 없음),
  `dva ci queue list`, `dva ci queue show <요청 ID>` 다. `dva ci queue drain` 은 쌓인 테스트를 띄우므로 옵션과
  상관없이 거절한다(devenv TASK-220 은 cobra 가 하위 명령을 찾는 방식으로 읽는다). 에이전트는 drain 을
  부르지 않는다. `dva ci queue window`(아래 «창 질의»)는 읽기 전용이라 옵션과 상관없이 조회로 허용한다.

### 입구 `dva ci --queue`

- 플래그. `--queue` 가 없으면 `dva ci` 는 지금과 같다.
  - profile 은 `dva ci` 와 같이 위치 인자이고 없으면 `commit` 이다.
  - `--subproject`·`--fresh` 는 `dva ci` 의 그 플래그를 그대로 쓴다. 열쇠의 fresh 는 636 과 같이
    «`--fresh` 또는 프로필의 `fresh`» 다(636 `internal/cirun/requestkey.go:139`, 요청 때는 작업 사본 설정의
    프로필). 그래서 fresh 요청이 fresh 가 아닌 결과를 받지 않는다(ADR-0013 9절). drain 은 «레코드의 fresh
    또는 head 프로필의 `fresh`» 를 넘긴다(`internal/cli/ci.go:139` 의 OR 와 같은 꼴). 열쇠가 fresh 면 실행도
    언제나 fresh 다. `--head` 로 고른 head 의 프로필만 fresh 이면 fresh 실행이 fresh 아닌 열쇠에 남는다. 이것은
    합칠 기회를 놓칠 뿐 fresh 요청이 fresh 아닌 결과를 받게 하지 않는다.
  - `--head <커밋>` 은 `--queue` 에서만 받는다. 없으면 root 작업 트리의 `rev-parse HEAD` 다.
  - `--rerun` 은 `--queue` 에서만 받는다. 뜻은 «요청 상태와 중복» 의 그것이다.
  - 옛 `--root` 는 두지 않는다. root 는 현재 디렉터리에서 `config.DiscoverFile` 로 찾은 설정 파일의
    디렉터리다. 이것은 `DVA_FILE` 이 없을 때 `dva ci` 가 쓰는 `c.FileDir()`(`internal/cli/ci.go:139`)와 같다.
- 플래그 모양 오류는 지금의 `dva ci` 처럼 타입 없는 오류다(`internal/cli/ci.go:59–80` 의 꼴, 종료 코드 1,
  문서 없이 루트의 실패 처리). 무엇을 읽기 전에 검사한다.
  - `--queue=false`(`--plan=false` 와 같이 거절해 가드를 비켜 가지 못하게 한다).
  - `--queue` 없는 `--wait`·`--head`·`--rerun`.
  - `--queue` 와 함께 쓴 `--lookup`·전역 `--dry-run`·`--plan`·`--static-only`·`--project`. `--project` 는
    자식 설정을 읽는 `ciOwner` 를 drain 이 쓰지 않으므로 받지 않는다.
  - `--wait` 와 함께 쓴 `--head`·`--rerun`. 동기 경로는 작업 사본을 돌리고, 요청 레코드는 아래의 넘김에서만
    쓴다.
- `--wait` 가 붙으면 그 뒤는 636 의 경로다(636 `internal/cirun/queue.go:84` `RunQueued`). 지금 636 은
  `--wait` 없는 `--queue` 를 분명한 오류로 거절한다(636 `internal/cli/ci.go:303–304`). 이 카드가 그 거절을
  비동기 입구로 바꾼다.
- **기다림 끝의 넘김(이 카드의 일, ADR-0013 5절).** `--queue --wait <최대대기>` 가 실행 전에 «queue wait
  ended»(636 `ErrQueueWait`, `internal/cirun/queue.go:48–50`·`:199–211`)로 끝나면, 636 의 CLI 는 그 오류를
  받은 자리에서 이 카드가 내보내는 요청 함수를 부른다. 그 함수는 비동기 입구의 2–7 과 «요청 기록»·«요청
  상태와 중복» 을 그대로 한다.
  - head 는 동기 요청이 열쇠에 쓴 HEAD(attestation 의 커밋)다. profile·subproject·fresh 도 동기 요청의
    값이다. `--rerun` 은 넘기지 않는다.
  - 작업 사본이 더러워 «입구» 의 6 에 걸리는 등 비동기 입구가 거절하면 요청 ID 는 없고, 그 이유를 문서에
    싣는다. 더러운 작업 사본은 커밋이 아니라 그 사본을 돌린 결과만 뜻이 있으므로 대기열에 넣지 않는다.
  - 넣었거나 같은 열쇠의 살아 있는 요청에 합쳤으면 그 요청 ID 를, 같은 열쇠의 끝난 요청이 있으면 그 요청
    ID 와 상태를 문서에 싣는다. 요청은 대기열에 남아 비동기 요청처럼 나중에 돈다.
  - 종료 코드는 넘김의 결과와 상관없이 1 이다. 이 호출이 결과를 얻지 못했기 때문이다. 문서는 이유
    `queue_wait_ended` 와 넘김 결과(`handoff`: 요청 ID·상태, 또는 거절 이유)를 담는다.
  - 이 카드가 들어오기 전 636 은 실행하지 않은 채 exit 1(`ErrQueueWait`)로 끝나고 요청 ID 를 주지 않는다.
    이 넘김은 그 동작만 바꾸고 636 의 기다림 규칙은 바꾸지 않는다.
  - 대기열 밖 실행에 root 가 막혀 `BusyError` 를 받은 뒤 다시 기다리는 동기 요청은 기다리기 전에 그 busy
    보고를 비운다. 그래서 그 뒤 어느 대기에서 기다림이 끝나도 넘김은 다른 실행의 보고를 싣지 않는다. 이것은
    636 e59036e4 가 했다(`internal/cirun/queue.go:255–265`, 시험
    `TestRunQueuedBudgetAfterBusyReturnsNoOtherRun` `queue_test.go:254`). 이 카드의 새 일이 아니다.
- `--wait` 없는 `--queue` 는 `DVA_CI_SUPERVISOR` 로 넘기지 않는다(`internal/cli/ci.go:85` 의 조건에
  dry-run·lookup·plan 과 같이 더한다). 테스트를 시작하지 않으므로 예산을 쓰지 않는다. `DVA_DEADLINE` 도
  쓰지 않는다. 형식이 잘못된 `DVA_DEADLINE` 은 지금처럼 루트가 명령 전에 1 로 끝낸다.
- 요청은 이 순서로 검사하고, 처음 걸린 것으로 끝난다.
  1. 플래그 모양: 위와 같이 1, 문서 없음.
  2. 환경: `DVA_FILE` 이 있으면 거절한다. 요청은 `DVA_FILE` 을 보지 않고 drain 은 받지 않으므로, 그대로
     두면 다른 설정을 요청한 것이 된다. `DVA_CI_PARENT_RUN` 이나 `DVA_RESOURCE_SUPERVISED` 가 있어도
     거절한다. `dva ci` 단계 안에서 낸 요청이 drain 실행에서 다시 요청을 낳지 않게 한다. 둘 다
     `invalid_request`(2)다.
  3. `-Z` 시험: «요청 기록» 의 `cat-file -h` 시험이다. 걸리면 `config_error`(2)다.
  4. 설정 찾기: `config.DiscoverFile(<현재 디렉터리를 EvalSymlinks 로 푼 경로>)` 가 실패하면
     `config_error`(2)다.
  5. root·head 검증: «요청 기록» 의 검증에 걸리면 `invalid_request`(2), root 가 head 의 디렉터리가 아니면
     `ignored_input`(1)이다.
  6. 작업 사본: `--head` 를 주지 않았고 root 작업 트리의 추적 파일이 head 와 다르면 거절한다
     (`git diff --quiet HEAD --`, `GIT_*` 뺀 환경, 이유 `dirty_worktree`, 2). 비동기 요청은 작업 사본이
     아니라 커밋을 검사하므로, 커밋하지 않은 변경이 든 것처럼 보이는 결과를 막는다. `--head` 를 준 요청은
     그 커밋을 고른 것이므로 받는다.
  7. 설정 읽기와 입력 검사: «요청 기록» 의 순서를 따른다.
  `invalid_request` 는 2 와 5 만 덮는다. 인자 모양 오류는 1 이고 `invalid_request` 가 아니다.
- profile 에 `admission` 블록이 없으면 요청 때 거절한다(이유 `admission_required`, 2). ADR-0013 1절: 그런
  프로필은 입장 임대를 받을 수 없어 단일 판정자와 CPU 몫을 비켜 간다. 이 검사는 작업 사본 설정으로 하고,
  drain 은 head 설정으로 다시 본다(«drain 한 번» 4.2). OCI·`child_ci` 단계가 있는 프로필은 지금 DVA 가
  admission 선언을 거절하므로(`internal/config/ci.go` 의 `validateCIProfile`) 여기서 함께 걸린다.

### 요청 레코드

- 저장소는 `statedir.HostRoot()` 의 `requests/` 다(`<uid home>/.local/state/sb/dva/requests`).
  `XDGRoot()` 는 쓰지 않는다. 요청은 에이전트 세션이 쓰고 drain 은 launchd 가 읽는데, 두 환경의 `HOME`·`XDG_STATE_HOME` 이
  다를 수 있다. CI 영수증과 resource admission 도 같은 이유로 HostRoot 를 쓴다
  (`internal/cirun/cirun_report.go:263` «sessions must share UID-owned resource locks»).
- 요청 기록은 git 을 `ciretry` 의 `cleanEnv`(`internal/ciretry/runner.go`)처럼 `GIT_*` 를 뺀 환경으로 부른다
  (훅이 물려준 `GIT_DIR` 이 `git -C` 를 돌리지 못하게). root 는 `filepath.EvalSymlinks` 로 정규화한 git 작업
  트리여야 한다. 그때 다음을 레코드에 남긴다.
  - `rev-parse --show-toplevel`: 작업 트리 꼭대기다. `filepath.EvalSymlinks` 로 푼다.
  - root 의 꼭대기 기준 상대 경로: `filepath.Rel` 이다. 결과가 `..` 이거나 `../` 로 시작하면 꼭대기 밖이라
    거절한다.
  - `rev-parse --path-format=absolute --git-common-dir`: 공통 디렉터리다. `filepath.EvalSymlinks` 로 푼다.
    링크를 거쳐 닿은 작업 트리의 요청도 같은 열쇠가 되게 한다.
  - `rev-parse --show-object-format` 의 답.
  head 는 그 형식의 전체 16진수다(sha1 40자, sha256 64자, 대문자는 소문자로 바꿔 열쇠와 레코드에 쓴다).
  `--head` 를 주지 않으면 `rev-parse HEAD` 의 답이다. head 는 `cat-file -e <head>^{commit}` 를 통과해야 한다.
  이 검증(git 작업 트리가 아님, 꼭대기 밖, head 형식·커밋)에 걸리면 레코드 없이 종료 코드 2(이유
  `invalid_request`, 상태 `rejected`)다.
- root 의 상대 경로가 head 의 디렉터리여야 한다(아래와 같은 `cat-file` 질의의 답이 `tree`, 꼭대기면 묻지
  않는다). 아니면(무시되었거나 커밋하지 않은 디렉터리) drain 이 시작 디렉터리를 찾지 못해 시도마다 heavy
  슬롯을 쓰므로 `ignored_input`(그 경로)이다. 이 검사는 root·head 검증에 들어 설정을 읽기 전이다.
- profile 이 그 head 의 `dva.yml` 에 있는지는 drain 이 본다. 요청이 찾은 설정 파일을 `filepath.EvalSymlinks`
  로 푼 경로가 꼭대기 밖에 있으면 종료 코드 2(이유 `config_outside_head`)로 거절한다(drain 과 같은 검사).
  설정 파일 자체도 아래 덮어쓰기·모듈 파일과 같이 head 로 가린다. 작업 사본에만 있으면(새로 만들었거나
  무시된 `svc/dva.yml`) drain 의 `DiscoverFile` 이 조상의 다른 `dva.yml` 을 찾아 다른 프로필을 돌릴 수
  있으므로 `ignored_input` 이다.
- 설정 파일의 꼭대기 기준 글자 경로를 레코드에 남긴다. 곧 `filepath.Rel(꼭대기, DiscoverFile(root))` 이고,
  파일 이름의 링크는 풀지 않는다(root 와 꼭대기는 이미 링크를 푼 경로다). drain 은 작업 트리 안의 설정만
  쓰기 때문이다(«cirun 변경» 의 설정 읽기). 열쇠에 넣는 설정 경로는 이와 달리 파일 이름의 링크까지 푼
  꼭대기 기준 경로이고(636 `requestkey.go:131–138`), 레코드에 따로 남긴다(아래 «열쇠»).
- 지금 `findConfig`(`internal/config/load.go:345`)는 내보내지 않고 `DVA_FILE` 을 먼저 읽는다(`:346`). 그래서
  `DVA_FILE` 을 보지 않고 위로 찾는 내보낸 함수 `config.DiscoverFile(dir) (string, error)` 를 새로 둔다(찾지
  못하면 오류). 요청과 drain 은 그 경로 f 로 설정을 `config.Load(<시작 디렉터리>, config.ForCI(),
  config.FromFile(f))` 로 읽는다(`FromFile` 이 있으면 `DVA_FILE` 을 보지 않는다, `internal/config/load.go`).
- 요청은 drain 작업 트리에서 달라질 설정 입력을 그때 본다(«작업 트리» 의 작업 트리에 없는 입력). 대상은 설정
  파일, 설정의 덮어쓰기 파일, 설정이 읽는 `modules:` 파일이다. `env_file` 은 head 로 보지 않는다(아래
  «`env_file`»).
  - 덮어쓰기 파일 이름은 `config.Load` 처럼 설정 파일 경로에서 끌어낸다(`internal/config/load.go`,
    `strings.TrimSuffix(경로, ".yml") + ".override.yml"`: `dva.yml` 이면 `dva.override.yml`,
    `dva.yaml` 이면 `dva.yaml.override.yml`). 모듈 경로는 설정 읽기가 푼 그대로다.
- 꼭대기 안 설정 입력은 작업 사본이 아니라 head 로 본다. `GIT_*` 뺀 환경에서 `git cat-file --batch-check
  --follow-symlinks` 에 `<head>:<그 파일의 꼭대기 기준 경로>` 를 준다(`git help cat-file`: `-e` 는 경로 중간의 커밋된
  디렉터리 링크를 따르지 않는다). drain 작업 트리에는 head 의 트리만 있으므로 이 답이 drain 이 볼 것이다.
  - 질의는 `--batch-check -Z` 로 하고 입력도 `<head>:<경로>\0` 으로 준다(입력과 답 모두 NUL 구분, 경로에
    줄바꿈이 있어도 풀 수 있게).
  - 요청과 drain 은 `-Z` 가 있는지 저장소 없이 시험한다. `cat-file` 은 옵션을 읽기 전에 저장소를 찾는다.
    그래서 저장소 밖에서 빈 입력으로 시험하면 `-Z` 가 없는 것과 저장소가 없는 것이 같은 종료 코드 128 이
    된다(drain 은 1 단계에서 아직 저장소를 모르고 launchd 는 `/` 에서 시작한다). 그래서 `GIT_*` 를 뺀 환경에
    `LC_ALL=C` 를 더해 `git cat-file -h` 를 부른다(`-h` 하나만 준다. 다른 옵션과 함께 주면 저장소를 먼저
    찾는다). 이 도움말은 저장소를 찾지 않고 종료 코드 129 로 표준 출력에 옵션 목록을 낸다. 그 줄 가운데
    하나가 `^\s+-Z\s` 에 맞아야 한다(줄마다 맞춘다). 종료 코드가 129 가 아니거나 맞는 줄이 없으면(`-Z` 가
    없는 판) 설정 오류(`config_error`)다.
  - 요청은 «입구» 의 3 에서, 곧 플래그 모양·환경 검사 뒤이고 설정 찾기·root·head 검증 앞에서 이 시험을
    한다(root 검사도 이 질의를 쓰므로). `-Z` 가 없으면 종료 코드 2 로 끝난다. drain 은 «drain 한 번» 1 의
    검사로 시험하고, `-Z` 가 없으면 아무것도 바꾸지 않고 종료 코드 2 로 끝난다.
  - `blob` 이면 head 에 있다. drain 작업 트리에 있으므로 받는다. 작업 사본에서 지운 커밋된 파일도 같다.
  - `tree` 는 파일이 아니다. `commit`(gitlink, 대상이 객체 저장소에 있음)은 아래 `submodule` 과 같다. 둘 다
    head 에 없는 것으로 본다.
  - `symlink`(꼭대기 밖을 가리키거나 절대 경로인 커밋된 링크. 절대 경로 링크는 꼭대기 안을 가리켜도 여기
    든다. 보수적으로 막는 것이다)는 drain 에서도 요청자 쪽 밖 파일을 읽으므로 종료 코드 2(이유
    `config_outside_head`)다.
  - `<oid> submodule`(gitlink)은 head 의 파일이 아니다. head 에 `.gitmodules` 가 있으면 drain 이 이미
    `submodules` 로 건너뛰지만, 분류를 닫기 위해 «head 에 없는 입력» 으로 본다.
  - 그 밖(`missing`·`dangling`·`loop`·`notdir`)은 head 에 없다. 작업 사본에 있으면 «head 에 없는 입력» 이다.
    무시된 파일, 스테이지만 한 파일, 무시된 링크(`dva.override.yml` → 커밋된 파일), 경로 중간의 무시된
    디렉터리 링크가 모두 여기에 든다. 작업 사본에도 없으면 입력이 아니다(덮어쓰기 파일이 없는 경우).
- 덮어쓰기·모듈 파일이 꼭대기 밖이면 종료 코드 2(이유 `config_outside_head`)다.
- **`env_file`.** 필수·선택 모두 head 가 아니라 요청자 작업 트리에서 읽는다. `env_file` 은 흔히 gitignore
  되어 head 에 blob 이 없으므로, 무시된 `.env` 를 받는다(`ignored_input` 으로 보지 않는다). 열쇠는 실행이
  실제로 읽을 내용을 잰다.
  - 푸는 법은 설정 읽기와 같다. `ResolveEnvFilePath(선언, c.EnvFileScope())`(`internal/config/envinput.go:420`)
    의 결과가 상대 경로면 `c.FileDir()` 에 이어 `filepath.Clean` 한다. 이것이 글자 경로 L 이다(절대 경로,
    링크를 풀지 않는다). «있음» 은 `InspectEnvFiles`(`:193`)와 같다(`os.Open` 이 `fs.ErrNotExist` 가 아님).
    그래서 끊긴 링크는 요청과 drain 에서 같게 «없음» 이다.
  - 항목마다 636 의 `EnvFileState`(위치, 있음, 내용 sha256)를 636 `requestKey` 와 같은 규칙으로 잰다
    (`requestkey.go:140–160`: 위치는 `EvalSymlinks` 로 푼 뒤 꼭대기 안이면 꼭대기 기준 경로, 밖이면 절대
    경로, 있으면 내용의 sha256, 없으면 `""`).
  - 필수 항목이 없음이면 레코드 없이 종료 코드 2(이유 `env_incomplete`)다. 내용의 올바름은 보지 않는다.
  - 레코드는 항목마다 L 과 `EnvFileState` 세 값을 선언 순서로 남긴다. 파일 내용이나 그 사본은 남기지
    않는다(비밀이 든다). 남는 것은 sha256 뿐이다.
- **drain 의 `env_file` 판정과 읽기.** 모든 요청(`--head` 포함)에서 drain 은 실행할 때 head 설정의 `env_file`
  선언을 요청자 설정 디렉터리(레코드의 꼭대기 + 설정 파일 글자 경로의 디렉터리)를 기준으로 위와 같이 풀어 L
  목록을 만든다. 그 L 마다 `EnvFileState` 를 다시 재고(꼭대기 안팎은 레코드의 꼭대기로 가린다) 레코드와
  견준다. 다음 가운데 하나면 `skipped`(이유 `env_file_drift`)다.
  - L 목록이 다름: 두 설정의 선언이 다름(head 에만 있는 선언 등), `${VAR}` 가 launchd 환경에서 다르게 풀림
    (`internal/config/environment.go`).
  - 있음이 바뀜: 어느 쪽으로든. 요청 때 있던 파일이 요청자 작업 트리가 회수되어 없어진 경우도 든다.
  - 내용 sha256 이나 링크를 푼 위치가 바뀜.
  같으면 실행은 바로 그 파일들을 읽는다. 지금 런타임은
  `newConfigEnvironmentAt`(`internal/cli/root.go:564–575`)에서 `result := c.EnvFileScopeAt(workDir)` 로
  범위(`*Environment`, `internal/config/envinput.go:438`)를 만들고
  `config.ApplyEnvFiles(c.EnvFile, c.FileDir(), result)`(`:273`, 둘째 인자가 상대 선언의 기준 디렉터리, 셋째가
  합칠 환경)로 읽는다. drain 은 둘째 인자를 drain 작업 트리의 `c.FileDir()` 대신 요청자 설정 디렉터리로 주고,
  풀이 범위도 요청 때와 같게 `c.EnvFileScopeAt(<요청자 설정 디렉터리>)` 로 만든다. 그 범위의 특수 변수 가운데
  설정 디렉터리 쪽(`NewEnvironment` 의 `cfgDir`, `internal/config/environment.go:32–43`)은 drain 트리의
  `c.FileDir()` 이라 요청 때와 다를 수 있다. 그래서 L 이 달라지면 위 비교가 `env_file_drift` 로 막는다. 잰 뒤
  읽기 전의 변경은 636 의 동기 경로와 같은 경쟁이다(`requestkey.go:147–148` 주석).
- 설정 파일·덮어쓰기·모듈 파일은 drain 에서도 «cirun 변경» 의 `config_outside_head` 검사를 받는다.
  `.sb/dva/` 의 나머지는 DVA 의 실행 상태라 입력이 아니다.
- 설정을 읽은 뒤 한 입력이 여러 규칙에 걸리면 이 순서로 하나만 쓴다. 요청 전체도 이 순서로 처음 걸린 규칙의
  종료 코드를 낸다. 그 앞의 검사는 «입구» 의 1–6 이다.
  1. 설정 오류(`config_error`, 2): 설정 읽기 실패, `env_file` 을 풀지 못함.
  2. `admission` 블록 없음(`admission_required`, 2).
  3. 꼭대기 밖 설정·덮어쓰기·모듈 파일(`config_outside_head`, 2).
  4. 설정·덮어쓰기·모듈 파일의 «head 에 없는 입력»(`ignored_input`, 1).
  5. `env_incomplete`(2).
- «head 에 없는 입력» 이 하나라도 있으면 레코드를 만들지 않고 `skipped`(이유 `ignored_input`, 그 경로들)를
  돌려준다. drain 에서 언제나 다른 설정으로 돌 요청이므로 에이전트가 곧바로 알게 한다(종료 코드 1).
- 레코드는 다음을 담는다: 요청 ID(`<UTC yyyymmddThhmmssZ>-<임의 16진수 8자>`), 열쇠, profile, subproject,
  fresh, root, 꼭대기, 상대 경로, 공통 디렉터리, head, 요청 시각, 요청자 UID, 상태, 시도 횟수, 결과 이유, 결과
  영수증 경로, 지금 시도의 lease claim ID, 설정 파일의 꼭대기 기준 글자 경로, 열쇠에 넣은 설정 경로(링크를 푼
  꼭대기 기준 경로), `env_file` 의 (L, `EnvFileState`) 목록, 요청
  때 본 class·코어 수·입장 대기·실행 제한(작업 사본 설정에서 읽은 짐작값, «drain 한 번» 4 의 거르기에만
  쓴다), drain 시도 기록.
- 열쇠는 이 카드가 계산하지 않는다. 636 의 `RequestKey.Digest`(636 `internal/cirun/requestkey.go:52–74`)
  가 정한다. 곧 압축 JSON 배열 `["v2", 공통 디렉터리, 상대 경로, subproject, profile, lower(head), 설정 파일의
  꼭대기 기준 경로, [[위치, 있음, 내용 sha256 또는 ""], …], fresh]` 의 sha256 16진수다(`SetEscapeHTML(false)`,
  끝 줄바꿈 없음, `:58–62`·`:66–72`). 더러운 작업 트리면 10번째 원소 `"dirty:"+입력 digest`
  (attestation 의 `Before`)가 붙는다(`:63–65`·`:161–166`).
  - 공통 디렉터리와 꼭대기는 링크를 푼 절대 경로이고, 상대 경로는 꼭대기면 `"."` 다(`:21–39`·`KeyLocation` `:93–116`).
  - fresh 는 `opts.Fresh || opts.Profile.Fresh` 다(`:139`, 위 «입구»).
  - 목록은 선언 순서의 `[위치, 있음, 내용 sha256]` 이다(`EnvFileState`, `:41–50`). 위치는
    `filepath.EvalSymlinks` 로 푼 뒤 꼭대기 안이면 꼭대기 기준 경로, 밖이면 절대 경로다. 있는 파일은 내용의
    sha256 16진수를, 없는 파일은 `""` 를 넣는다(`:140–160`). `env_file` 은 흔히 gitignore 되어 Git 입력
    digest 가 덮지 않으므로, 내용이 없으면 root 가 빠진 열쇠에서 `.env` 내용이 다른 두 작업 트리가 한 결과를
    나눠 가진다. 설정 파일 경로도 링크를 푼 뒤 꼭대기 기준이다(`:131–138`).
  - 새 내보낸 열쇠 함수는 없다. 요청 입구와 기다림 끝의 넘김은 `cirun.RequestKey{…}`(`:21–39`)를 채워
    내보낸 `(RequestKey).Digest()` 를 부른다. Git 풀이(공통 디렉터리, 꼭대기, 상대 경로)는 636 이 내보낸
    `cirun.KeyLocation(ctx, root) (commonDir, top, relPath string, err error)`(`:93–116`)로 얻는다
    («동기 경로와 같이 쓰는 것»). `Head` 는 요청이 푼 커밋이고, 비동기 요청은 커밋을 돌리므로 `DirtyDigest` 는
    비어 10번째 원소가 없다. `ConfigPath` 는 `top` 기준이다. `EnvFiles` 는 «`env_file`» 에서 잰 `EnvFileState`
    목록이다. `--head` 여도 작업 트리의 파일을 잰다(head 의 blob 을 읽지 않는다). 깨끗한 작업 트리에서
    `--head` 가 HEAD 와 같으면 636 `requestKey` 와 같은 열쇠가 되어 동기 경로와 합쳐진다.
  - drain 은 레코드의 열쇠를 쓴다. 레코드의 설정 경로와 `env_file` 목록은 열쇠와 따로 «요청 기록» 의 글자
    경로 L 과 `EnvFileState` 로 남긴다. 그것은 drain 의 `config_drift`·`env_file_drift` 판정용이다. 열쇠의
    위치(링크를 푼 경로)와 판정의 L(글자 경로)은 쓰임이 달라 둘 다 둔다. drain 이 실행 직전에 다시 잰
    `EnvFileState` 가 레코드와 같을 때만 돌므로(«`env_file`» 의 drain 판정), 열쇠가 약속한 내용과 다른
    `.env` 로 돈 결과가 그 열쇠의 flight 기록에 남지 않는다. 같으면 레코드 값과 다시 잰 목록으로
    `RequestKey` 를 다시 만들어 `Digest()` 가 레코드의 열쇠와 같은지 본다. 그 `ConfigPath` 는 글자
    경로가 아니라 레코드의 열쇠에 넣은 설정 경로다. 그래서 커밋된 설정 파일이 트리 안 다른 파일을 가리키는
    링크여도 K 와 같다. 다르면 `env_file_drift` 다.
  - 열쇠의 한계 셋 가운데 `env_file` 밖의 둘을 `docs/ci-queue.md` 와 같이 적는다(636
    `docs/ci-queue.md:107–113`).
    - 프로세스 환경 변수는 열쇠에 없다. 같은 열쇠로 합친 요청은 처음 요청자(비동기면 drain)의 환경에서 나온
      결과를 받는다.
    - Git 입력 digest 는 파일 권한 비트 전체를 잰다(`internal/cirun/ci_reuse.go:319`·`:329` 의
      `Mode().String()`). Git 은 실행 비트만 기록하므로, 권한이 다른 작업 트리끼리는 열쇠가 같아도 합치는
      판정(636 `joinFlight` 의 digest 재측정)에서 갈려 각자 실행한다. 더러운 작업 트리는 그 digest 가 열쇠에
      들어가 권한이 다르면 열쇠부터 다르다.
  - 요청한 작업 트리의 경로(root·꼭대기)는 넣지 않는다(사용자 결정 «중복 기준 root 빼는 걸로»). 같은 저장소의
    다른 작업 트리 10곳이 같은 커밋·프로필을 요청해도 실행은 한 번이고, 모두 같은 요청 ID 와 같은 결과를
    받는다. drain 은 코드와 설정을 공통 디렉터리·head·상대 경로로 만든 자기 작업 트리에서 읽고, 요청자 작업
    트리에서는 `env_file` 만 읽는다(«요청 기록» 의 «`env_file`»).
  - 그래서 `env_file` 은 작업 트리마다 다를 수 있으므로 (위치, 있음, 내용 sha256) 목록을 열쇠에 넣는다. 꼭대기
    안 항목의 위치는 꼭대기 기준 경로라 작업 트리마다 같고, 내용이 다르면 열쇠가 다르다. 열쇠가 같은 요청은
    같은 `env_file` 내용을 가졌으므로 결과는 요청자와 무관하다.
  - 레코드의 root·꼭대기는 처음 요청자의 값이다(영수증의 `request` 객체도 그렇다). 합쳐진 요청자는 레코드에
    남기지 않는다. 각자 돌려받은 요청 ID 로 결과를 찾는다.
- 모든 쓰기는 `requests/lock` 에 배타 flock 을 잡고 임시 파일 + rename 으로 한다. 잠금은 상태 바꿈 한 번
  동안만 잡고 실행 내내 잡지 않는다. 잠금 대기는 5초까지이고, 넘으면 저장소 오류로 끝난다. 읽기(`list`·
  `show`)는 같은 파일에 공유 flock 을 잡고, 대기 한계도 같은 5초다(넘으면 저장소 오류 5). `requests/` 나
  잠금 파일이 없으면 `list` 는 만들지 않고 빈 목록을 보이고, `show` 는 없는 요청으로 본다. 파일은 0600,
  디렉터리는 0700 이다. 레코드는 `O_NOFOLLOW` 로 열고 소유자·모드·일반 파일을 확인한다(`resourceadmission`
  의 `openPrivateRegular` 와 같은 검사).

### 요청 상태와 중복

- 상태: `pending`, `running`, 끝난 상태 `pass`·`fail`·`unknown`·`skipped`. `running` 은 drain 이 꺼낸 순간부터
  결과가 정해질 때까지다(입장 대기 포함).
- 바뀜:
  - `pending → running`: 꺼냄.
  - `pending → skipped`: 후보로 볼 때 작업 트리·설정·프로필·몫 판정에서(«drain 한 번» 4).
  - `pending → pass·fail`: 같은 열쇠의 동기 실행 결과를 받음(«동기 경로와 같이 쓰는 것», 이유 `joined`).
  - `pending → pending`: 시도 횟수 그대로. drain 시도 기록만 는다(`flight_busy`, 창·부하·경계로 미룸).
    합류 판정 오류(`join_check_error`)도 그대로 두고 drain 을 멈춘다.
  - `running → pending`(시도 횟수 그대로): «결과 대응» 표의 `pending` 줄 모두다.
  - `running → pending`(시도 횟수 +1): `unknown` 이고 횟수가 schedule 의 `max_attempts` 미만.
  - `pending → pending`·`pending → unknown`: 작업 트리를 만들지 못한 `worktree_add_failed`, 시도 횟수 +1.
  - `running → pass·fail·skipped`, 그리고 `running → unknown`(횟수가 상한에 닿음)은 끝난 상태다.
- 열쇠마다 살아 있는(`pending`·`running`) 요청은 하나뿐이다. 같은 열쇠의 요청이 살아 있으면 새로 만들지 않고
  그 요청을 돌려준다. 같은 열쇠의 마지막 요청이 끝났으면 새로 만들지 않고 그 결과를 돌려준다(`pass` 든
  아니든). 같은 head 의 같은 프로필은 같은 결과를 내므로 실패를 자동으로 다시 돌리지 않는다.
- 순서: 요청은 «입구» 의 1–6 을 하고, 설정을 읽고 «요청 기록» 의 입력 검사를 한 뒤 열쇠를 만든다(열쇠가
  입력 목록을 담으므로 합쳐질 요청도 매번 검사한다). 그 다음 위의 중복 규칙과 `--rerun` 상한이 돌려줄 것을
  정한다.
  - 열쇠를 만들기 전에 끝난 요청(검증 실패, 설정 오류, `admission_required`, `ignored_input`,
    `dirty_worktree` 등)은 레코드를 만들지 않으므로 `--rerun` 몫을 쓰지 않는다.
  - 검사는 잠금 밖에서 하므로, 만들기는 배타 잠금을 잡은 뒤 rename 바로 앞에서 중복 규칙과 `--rerun` 상한을
    다시 본다. 그 사이 같은 열쇠의 요청이 생겼으면 만들지 않고 그 요청이나 결과를 돌려준다.
- `--rerun` 은 마지막 결과가 `pass` 가 아닐 때 새 요청을 만든다. 열쇠마다 요청은 처음 1건과 `--rerun` 1건,
  모두 2건까지다. 그 뒤의 `--rerun` 은 새 요청 없이 마지막 결과와 이유 `rerun_limit` 을 돌려준다. 그래서 같은
  head 의 결정적 실패를 에이전트가 거듭 요청해도 heavy 슬롯은 열쇠마다 최대 2회(각 `max_attempts` 안)만 쓴다.
  `retention` 이 지나 끝난 레코드가 지워지면 그 열쇠의 상한도 처음부터 센다. 의도한 동작이다.
  `dva ci retry-failed` 는 쓰지 않는다. Go 시험 실패만 다루고, 기록의 root 인 drain 작업 트리가 없어져 닿을 수
  없으며, 결과가 프로필을 만족하지 않는다(`internal/cli/ci_retry.go`).
- 종료 코드:
  - 0: 요청이 기록·합쳐졌거나 `pass` 를 돌려줌.
  - 1: `fail`·`unknown`·`skipped` 를 돌려줌. 요청 때의 `ignored_input` 은 `skipped` 라 1 이다.
  - 2(상태 `rejected`): 환경·root·head 검증 실패(`invalid_request`, «입구» 의 2·5), `dirty_worktree`, 설정
    오류(`config_error`: `DiscoverFile` 실패, 설정 읽기 실패, `env_file` 을 풀지 못함, `-Z` 가 없는 git),
    `admission_required`, 꼭대기 밖 설정·덮어쓰기·모듈 파일(`config_outside_head`), 없는 필수 env
    파일(`env_incomplete`).
  - 5: 레코드 저장소 오류(잠금·입출력).
  1·2·5 는 타입 종료 오류(`requestExit`, drain 의 `drainExit` 와 같은 방식, «drain 한 번» 5)로 낸다.
- 타입 없는 종료: 플래그 모양 오류(«입구»), 루트가 명령 전에 끝내는 오류(형식이 잘못된 `DVA_DEADLINE`, cobra
  인자 오류), 타입 없는 내부 오류는 지금처럼 1 이다. 이때는 문서를 내지 않고 루트의 실패 처리(`--json` 이면
  실패 봉투)를 따른다.
- 그 밖의 종료는 drain 처럼 문서를 하나 내고(`--json` 이면 JSON, 실패 봉투 없음) `requestExit` 는 그 뒤에
  끝낸다. 문서에는 요청 ID·상태·이유·영수증 경로·`exit_code` 가 있다. 레코드 없이 끝나면 요청 ID·영수증 경로
  없이 상태(`skipped` 나 `rejected`)·이유·`exit_code` 와, `ignored_input` 이면 그 경로 목록(`paths`)을 낸다.
  같은 입력과 상태에서 출력은 같다.

### 조회 `dva ci queue list`·`show`

- 둘 다 요청 레코드만 읽는다. 프로젝트 설정을 읽지 않고(`dva ci status` 와 같이), lease·작업 트리·요청
  상태를 바꾸지 않고, 어떤 단계도 시작하지 않는다. 기다리지 않는다.
- `list [--all]`: 살아 있는 요청을 요청 시각 순으로 보인다. 요청마다 마지막 drain 시도 이유를 함께
  보인다. `--all` 은 보존 기간 안의 끝난 요청도 보인다.
- `show <요청 ID>`: 그 요청의 상태·이유·영수증 경로·시도 횟수·drain 시도 기록을 보인다. 요청이 끝났으면
  요청 입구가 끝난 요청에 내는 것과 같은 필드를 담는다.
- 종료 코드:
  - 0: 조회 성공. 요청의 결과가 `fail` 이어도 0 이다. 결과는 문서의 상태로 본다.
  - 2(상태 `rejected`): `show` 의 요청 ID 가 형식에 맞지 않거나 레코드가 없음(`retention` 으로 지워진 것
    포함). 이유 `unknown_request` 다.
  - 5: 레코드 저장소 오류(공유 잠금 대기 5초 초과, 입출력).
  2·5 는 `requestExit` 로 낸다(문서 하나, 실패 봉투 없음). cobra 인자 오류(`show` 의 인자 개수)는 지금처럼
  1 이고 루트의 실패 처리를 따른다.

### 동기 경로와 같이 쓰는 것

TASK-636 과 나눈 일(TASK-635 의 같은 절) 가운데 이 단계의 것이다.

- **중복 열쇠.** 636 `RequestKey`(`internal/cirun/requestkey.go:21–39`)와 `Digest`(`:52–74`)다. 배열과 정규화는
  «요청 기록» 에 옮겨 적었다. 새 내보낸 열쇠 함수는 없다. 요청 입구와 넘김은 `RequestKey{…}` 를 채워
  `Digest()` 를 부르고, Git 풀이만 `KeyLocation` 으로 한다. `env_file` 목록과 설정 파일은 이 카드가 채운다
  («요청 기록» 의 «`env_file`»). «요청 기록» 의 `cat-file -Z` 검사는 이 카드의 것이고 열쇠에는 들지 않는다.
- 636 이 정할 것: 같은 K 의 끝난 비동기 요청(`fail` 포함)이 있을 때 동기 `--wait` 가 그 결과를 돌려줄지
  다시 돌릴지. 이 카드는 그 판정에 쓸 수 있게 열쇠로 마지막 요청을 찾는 읽기 함수를 내보낸다.

## Completion Criteria

- [ ] 비동기 입구와 그 플래그·거절 순서가 문서에 적힌다 | verify: `rg -q -F -- '--rerun' docs/ci-queue.md`
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue list' docs/ci-queue.md`
- [ ] 요청 조회 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue show' docs/ci-queue.md`
- [ ] 기다림 끝의 넘김이 문서에 적힌다 | verify: `rg -q -F 'queue_wait_ended' docs/ci-queue.md`
- [ ] 둘째 기다림 명령이 없다(요청 ID 로 기다리는 하위 명령을 두지 않음) | verify: human — `dva ci queue --help` 의 하위 명령이 `list`·`show`·`window`·`drain` 뿐이고 `dva resource --help` 에 `wait` 가 없음을 확인한다
- [ ] `queue` 가 `status`·`logs` 옆의 예약 프로필 이름이다(`internal/config/ci.go` 의 두 검사) | verify: `rg -q -F '"queue"' internal/config/ci.go`
- [ ] 프로필 이름 `queue` 의 거절이 CHANGELOG `[Unreleased]` 에 호환을 깨는 변경으로 적힌다 | verify: `rg -q 'Breaking.*queue' CHANGELOG.md`
- [ ] `--wait` 없는 `--queue` 는 어떤 프로필 단계도 시작하지 않고 supervisor 로 넘기지 않으며, 레코드는 `statedir.HostRoot()` 아래에 잠금과 rename 으로 쓰인다 | verify: human — 단위 시험의 실행 기록을 확인한다(시험은 대기열·CI·사용자가 돌린다)
- [ ] 플래그 모양 오류(`--queue=false`, `--queue` 없는 `--wait`·`--head`·`--rerun`, `--queue` 와 `--lookup`·`--dry-run`·`--plan`·`--static-only`·`--project`, `--wait` 와 `--head`·`--rerun`)는 문서 없는 1 이고, `DVA_FILE`·중첩 표시는 `invalid_request`(2), `--head` 없이 추적 파일이 바뀐 작업 트리는 `dirty_worktree`(2), `admission` 블록이 없는 프로필은 `admission_required`(2)이며, root 는 현재 디렉터리에서 찾은 설정 파일의 디렉터리다 | verify: human — 입구 시험의 사례와 실행 기록을 확인한다
- [ ] 같은 열쇠의 살아 있는 요청과 끝난 결과는 새 요청을 만들지 않고, `--rerun` 은 열쇠마다 1회뿐이며, 같은 저장소의 다른 작업 트리에서 같은 커밋·상대 경로·프로필을 요청하면 같은 요청 ID 를 받고 실행은 한 번이고, `--fresh` 요청은 fresh 가 아닌 요청과 다른 열쇠이고, 대문자 head 는 소문자 head 와 같은 열쇠이고, `${VAR}` 나 꼭대기 밖 파일로 `env_file` 목록이 다르거나 같은 위치의 `env_file` 내용(무시된 `.env` 포함)이 다르면 다른 열쇠이며, 열쇠의 fresh 는 `--fresh` 또는 프로필 `fresh` 이고, 열쇠는 636 `RequestKey{…}`·`KeyLocation`·`Digest()` 로 만들어(이 카드에 따로 계산·새 열쇠 함수가 없음) 깨끗한 작업 트리에서 v2 배열의 sha256 과 같다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] `--queue --wait` 가 기다림 한계에 닿으면 넘김이 요청을 넣거나 같은 열쇠의 요청을 찾아 그 ID 를 보이고(`queue_wait_ended`, `handoff`), 더러운 작업 트리 등 넘김 거절이면 ID 없이 까닭을 보이며, 어느 쪽이든 종료 코드는 1 이다 | verify: human — 넘김 시험의 사례와 실행 기록을 확인한다
- [ ] `list`·`show` 는 설정을 읽지 않고 상태·lease·작업 트리를 바꾸지 않으며, `show` 는 회수된 작업 트리의 요청도 ID 로 찾고, 없는 ID 는 2(`unknown_request`), 저장소 오류는 5 를 타입 종료로 낸다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [ ] 요청 root 가 head 의 디렉터리가 아니거나 요청이 찾은 설정 파일이 head 에 없으면 `ignored_input` 이고, drain 이 찾은 설정 파일이 레코드의 글자 경로와 다르면(조상의 `dva.yml`) `config_drift` 로 `skipped` 이되 링크 아래의 `HostRoot()` 와 커밋된 설정 링크는 `config_drift` 가 아니며, 요청자 작업 트리에 없는 필수 env 파일은 요청이 `env_incomplete`(2)로 거절하고(내용의 올바름은 보지 않는다), 한 입력이 여러 규칙에 걸리면 정한 순서를 따르며, `cat-file -Z` 답의 `blob` 만 있음이고 `tree`·`commit`·`submodule` 은 없음이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 작업 트리 밖 설정(`config_outside_head`, 설정·덮어쓰기·모듈 파일의 심볼릭 링크 포함)·서브모듈·`env_file` 의 (L, `EnvFileState`) 목록의 차이(`env_file_drift`: 선언·`${VAR}` 풀이가 달라진 목록, 어느 쪽으로든 바뀐 있음, 요청자 작업 트리가 회수되어 없어진 파일, 바뀐 내용 sha256, `--head` 요청 포함)는 실행 전에 `skipped` 이고, 목록이 같으면 drain 은 레코드의 요청자 설정 디렉터리에서 `env_file` 을 읽어 실행하며(무시된 `.env` 는 `ignored_input` 이 아님), 레코드에는 `env_file` 내용이나 사본 없이 sha256 만 남고, head 에 없는 꼭대기 안 설정 입력(끌어낸 덮어쓰기 파일·모듈 파일, 스테이지만 한 파일, 무시된 심볼릭 링크와 경로 중간의 무시된 디렉터리 링크 포함, `--follow-symlinks` 로 본 head 기준)은 요청이 레코드 없이 `ignored_input` 으로 돌려주되 커밋된 디렉터리 링크를 거친 head 의 입력은 받아들이고, 열쇠는 `RequestKey{…}` 와 `KeyLocation`·`Digest()` 로만 만들고, 입력 검사는 열쇠를 만들기 전에 합쳐질 요청에도 매번 돌고 중복 규칙과 `--rerun` 상한은 잠금 안에서 다시 보며 검사에서 끝난 요청은 `--rerun` 몫을 쓰지 않으며, 프로세스를 띄우기 전 실패한 단계(`launch_failed`)만 있는 결과는 `unknown` 이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 요청과 drain 은 저장소 밖(`/` 포함)에서도 `git cat-file -h` 로 `-Z` 를 시험하고, 없으면 요청은 플래그 모양·환경 검사 뒤 설정 찾기·root·head 검증 전에 2(`config_error`), drain 은 아무것도 바꾸지 않고 2 로 끝난다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 입구의 종료 코드(환경·root·head 검증 실패 2 `invalid_request`, `dirty_worktree` 2, `admission_required` 2, 설정 오류 2, 플래그 모양 오류와 내부 오류 1 은 문서 없음)와 꼭대기 밖 설정 거절(심볼릭 링크를 푼 경로)이 위와 같다 | verify: human — 요청 시험의 결과를 확인한다

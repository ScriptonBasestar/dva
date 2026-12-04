---
id: TASK-635
title: "ci: queue CI run requests with dva ci --queue and drain them in the KST windows"
type: feature
priority: P1
effort: L
exec-tier: strong
status: todo
created: 2026-12-04
---
<!-- size-limit: exempt, ceiling: 130000 bytes, 1110 lines -- 요청·drain·복구·636 경계의 설계 정본 하나다. 2026-12-04 ADR-0013 의 코어·점수 몫, 기다림 끝 넘김, 636 함수 인용이 더해져 100000 에서, 같은 날 창 질의 명령·env 내용 열쇠·heavy 자리가 더해져 112000 에서, 2026-12-05 636 과 합의한 env 판정(요청자 위치에서 다시 잼)·drain 자리·잠금 순서·예약 이름의 호환 깨짐·종료 코드 6 근거가 더해져 1040 줄에서, 같은 날 drain 의 합류 재검사(열쇠 함수 분할·열쇠의 설정 경로·`join_check_error`)가 더해져 1080 줄에서 올렸다. 상한에 닿았으므로 구현은 단계 카드로 나눈다. 절들이 서로를 번호(«drain 한 번» 4.3 등)로 가리키고 Completion Criteria 가 그 규칙을 그대로 묶으므로, 나누면 상호 참조와 verify 범위가 갈라진다. 이 상한에 닿으면 구현을 단계 카드로 나눌 근거로 본다. -->

## Summary

개발 장비의 에이전트는 테스트를 시작하지 않는다(devenv ADR-0011). 미룬 테스트를 돌릴 유휴 실행은 입력 유휴
45분을 기다리다 거의 돌지 못한다(devenv MON-007 최초 기록: 2026-12-04 기준 83시간 미실행). 정본 결정은 devenv
ADR-0013(«미룬 테스트는 dva 대기열과 KST 시간대 창에서 돈다», 2026-12-04, ce-devenv 브랜치
`dev/claude/mst/docs/adr-0013-queue-windows`, develop 에 8bf223de8 로 통합)이다. 이 카드가 따르는
사용자 결정(2026-12-04)은 다음과 같다.

- 입구는 하나다. 선택지 «--queue / --wait (Recommended)» 와 «--queue가 비동기지? 비동기가 기본값으로 하고
  동기실행을 … 파라미터를 붙이도록 만들어야한다. 그게 특별한 경우다.» 를 따른다.
  - `dva ci <profile> --queue` 는 요청을 넣고 요청 ID 를 돌려주는 비동기 기본값이다. 이 카드가 맡는다.
  - `dva ci <profile> --queue --wait <최대대기>` 는 결과를 기다리는 동기 특수 경우다. dva TASK-636 이
    맡는다.
  - 따로 `dva resource request` 같은 입구를 두지 않는다.
- 창(`Asia/Seoul`)은 세 가지다(ADR-0013 1절).
  - 02:00–08:00 은 열린 창이다.
  - 09:00–16:00 은 집중 창이다. «집중근무시간에 무시되는건 heavy만이고», heavy 가 아닌 일은 CPU 몫 안에서
    돈다.
  - 그 밖은 5분 평균 load 가 기준 아래일 때만 시작한다.
  - 창과 기준은 schedule 파일에 있다. 읽기와 판정은 636 이 `internal/cirun` 에 두고 이 카드가 부른다
    («동기 경로와 같이 쓰는 것»).
- CPU 몫은 «cpu 20이면 10정도는 풀어주면 여기서 큐를 돌리면 된다», «항상 절반은 아니고 작업스펙에 따라
  조율필요. 적절히» 에서 온다. ADR-0013 3절(develop d452720f1)이 모든 창에서 함께 걸리는 두 상한으로 정하고 이 카드에
  맡겼다(아래 «CPU 몫»). 선언한 코어 수의 합은 논리 코어의 절반 이하, 입장 점수는 전체의 절반 이하다.
- 중복 기준은 «중복 기준 root 빼는 걸로» 다. 같은 내용의 요청은 작업 트리가 달라도 한 번만 돈다.
- 큐의 역할은 «둘 다 유지» 다. foundation-devbox `docs/dev-loop-speed-direction.md` 의 D3·D7 은 통합 검증
  큐와 호스트 실행기를 pipechain 에 둔다(ce-agent-kit TASK-581 의 제출·재개 포트). 이 카드의 대기열은 **이
  호스트의 미룬 테스트**만 다룬다. 통합 판정 튜플(저장소, 후보 SHA, 대상 SHA, 등급)의 제출과 순서·중복 제거는
  맡지 않는다. 두 대기열이 같은 heavy 슬롯을 쓰므로 drain 은 같은 host admission 정책으로 입장한다.

지금 DVA 에는 실행을 «요청만 기록» 하는 경로가 없다. `dva resource run` 과 `admission` 을 선언한 `dva ci`
프로필은 입장을 기다린 뒤 그 자리에서 실행한다(`docs/ci-resource-admission.md`). 이 카드는 다음을 더한다.
devenv 가드가 이 이름을 글자 그대로 판정하므로(devenv TASK-220, TASK-215 범위 3) 이름을 바꾸면 가드도 같이
바꾼다.

1. **요청** `dva ci [profile] --queue [--subproject <이름>] [--head <커밋>] [--fresh] [--rerun]`(아래
   «입구»): 요청 레코드를 쓰거나 이미 있는 요청·결과를 돌려주고 곧바로 끝난다. 어떤 프로필 단계도 시작하지
   않는다.
2. **대기 목록** `dva ci queue list [--all]`: 요청 레코드만 읽어 대기·실행 중 요청을 요청 시각 순으로, 요청마다
   마지막 drain 시도 이유(예 `worktree_retained`)와 함께 보인다. `--all` 은 보존 기간 안의 끝난 요청도
   보인다.
3. **요청 조회** `dva ci queue show <요청 ID>`: 요청 하나의 상태·이유·영수증 경로를 보인다. 요청한 작업
   트리가 회수된 뒤에도 요청 ID 만으로 결과를 찾는다(ADR-0013 7절의 «다음 에이전트 세션이 영수증을 확인»).
4. **비우기** `dva ci queue drain --policy <절대경로> --schedule <절대경로>`(`--policy` 는
   `DVA_RESOURCE_POLICY`, `--schedule` 은 `DVA_CI_SCHEDULE` 로도 받는다): 호스트 실행기(devenv launchd,
   ADR-0013 4절의 30분 주기)가 부르는 한 번의 비우기다. 아래 «drain 한 번» 을 따른다.

모두 루트의 전역 `--json` 으로 한 줄 JSON 을 낸다(`dva --json ci --queue …` 도 같은 꼴이다).

이 카드는 TASK-636 뒤에 구현한다. schedule 읽기·창 판정과 중복 열쇠는 636 이 `internal/cirun` 에 두는
함수를 부르고 베끼지 않는다(«동기 경로와 같이 쓰는 것»).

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
    `### Changed` 에 `**Breaking.**` 으로 시작하는 항목(기존 표기, `CHANGELOG.md` 의 0.1.x 절)으로 적고, 그 줄에 프로필 이름 `queue` 를 적어 이름을 바꾸라고 안내한다.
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
  ended»(636 `ErrQueueWait`, `internal/cirun/queue.go:48–50`·`:199–210`)로 끝나면, 636 의 CLI 는 그 오류를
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

- 저장소는 `statedir.HostRoot()` 의 `requests/` 다(`<uid home>/.local/state/sb/dva/requests`). `XDGRoot()` 는
  쓰지 않는다. 요청은 에이전트 세션이 쓰고 drain 은 launchd 가 읽는데, 두 환경의 `HOME`·`XDG_STATE_HOME` 이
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
  꼭대기 기준 경로이고(636 `requestkey.go:130–138`), 레코드에 따로 남긴다(아래 «열쇠»).
- 지금 `findConfig`(`internal/config/load.go:345`)는 내보내지 않고 `DVA_FILE` 을 먼저 읽는다(`:346`). 그래서
  `DVA_FILE` 을 보지 않고 위로 찾는 내보낸 함수 `config.DiscoverFile(dir) (string, error)` 를 새로 둔다(찾지
  못하면 오류). 요청과 drain 은 그 경로 f 로 설정을 `config.Load(<시작 디렉터리>, config.ForCI(),
  config.FromFile(f))` 로 읽는다(`FromFile` 이 있으면 `DVA_FILE` 을 보지 않는다, `internal/config/load.go`).
- 요청은 drain 작업 트리에서 달라질 설정 입력을 그때 본다(«작업 트리» 의 작업 트리에 없는 입력). 대상은 설정
  파일, 설정의 덮어쓰기 파일, 설정이 읽는 `modules:` 파일이다. `env_file` 은 head 로 보지 않는다(아래
  «`env_file`»).
  - 덮어쓰기 파일 이름은 `config.Load` 처럼 설정 파일 경로에서 끌어낸다(`internal/config/load.go`,
    `strings.TrimSuffix(경로, ".yml") + ".override.yml"`: `dva.yml` 이면 `dva.override.yml`, `dva.yaml` 이면
    `dva.yaml.override.yml`). 모듈 경로는 설정 읽기가 푼 그대로다.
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
  같으면 실행은 바로 그 파일들을 읽는다. 지금 런타임은 `newConfigEnvironmentAt`(`internal/cli/root.go:566–575`)
  에서 `result := c.EnvFileScopeAt(workDir)` 로 범위(`*Environment`, `internal/config/envinput.go:438`)를 만들고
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
    나눠 가진다. 설정 파일 경로도 링크를 푼 뒤 꼭대기 기준이다(`:130–138`).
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
  - 열쇠의 한계 셋 가운데 `env_file` 밖의 둘을 `docs/ci-queue.md` 와 같이 적는다(636 `docs/ci-queue.md:105–111`).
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

### 창 질의 `dva ci queue window`

ADR-0013 은 devenv 의 bash 예약 실행기(`config/nightly-audit/run.sh`)가 창 판정을 dva 에 묻게 하고, 그 명령의
이름을 이 카드에 맡겼다. devenv 가 창 표와 DST 규칙을 bash 로 다시 만들지 않게 하려는 것이다.

- 꼴: `dva ci queue window --class <light|heavy> --wait-timeout <기간> --execution-timeout <기간>
  [--schedule <경로>] [--policy <경로>]`. 기간 플래그의 이름과 뜻은 `dva resource run` 의 같은 이름 플래그
  (`internal/cli/resource.go:286–291`)와 같다. 그래서 예약 실행기는 그 단계를 감쌀 `dva resource run` 에 줄
  값을 그대로 넘긴다. schedule 경로는 `--schedule`, 없으면 `DVA_CI_SCHEDULE`, policy 경로는 `--policy`,
  없으면 `DVA_RESOURCE_POLICY` 다(drain 과 같다).
- 판정은 drain·`--wait` 와 같은 636 함수만 쓴다(636 브랜치, 아래 «동기 경로와 같이 쓰는 것»).
  1. `cirun.ReadSchedule(path)` 로 `*Schedule` 을 얻는다.
  2. policy 를 `resourceadmission.ReadPolicy` 로 읽어 `aging_interval` 로 `(*Schedule).CheckPolicy(aging)` 를
     부른다. `--wait` 도 같은 검사를 한다(636 `internal/cirun/queue.go:123`). 그래서 drain·`--wait` 가 거절할
     schedule 에 이 명령이 «시작 가능» 이라고 답하지 않는다.
  3. `(*Schedule).EffectiveLimit(ProfileLimits{Timeout: execution-timeout, WaitTimeout: wait-timeout})` 로 L.
  4. `(*Schedule).Gate(지금, class == heavy, L, cirun.SampleHost())` 가 `GateDecision{Start, Mode, Reason}`
     을 낸다. `SampleHost()` 는 load5·CPU 수·스왑 사용량을 읽는다.
  이 명령은 창·한계 계산을 따로 두지 않는다. `grace` 는 schedule 에서 오므로 예약 실행기는 그 값을 몰라도 된다.
- 문서(`--json` 이면 한 줄 JSON): `start`, `mode`(`open`·`load`·`focus`), `reason`(보류 까닭, 시작 가능이면
  없음), `effective_limit`(L), `next_focus_start`(B, `(*Schedule).NextFocusStart(지금)`, «636 에 필요한
  것»), `host`
  (`load5`·`cpus`·`swap_used`, 읽지 못했으면 오류 글).
- 읽기 전용이다. 읽는 것은 schedule 파일, policy 파일(`aging_interval` 만 쓴다), 호스트 표본뿐이다. 프로젝트
  설정·요청 레코드·lease 상태를 읽지 않고, lease·상태·파일을 바꾸지 않으며, 단계를 띄우지 않고 기다리지
  않는다. 그래서 가드가 조회로 허용한다(«이름과 자리»). 대답은 그 순간의 것이고 자리를 잡아 두지 않는다. 실제
  입장은 그 뒤의 `dva resource run --queue-share` 가 한다(«CPU 몫»). heavy 자리(`max_heavy`)와 ADR-0006 점수
  계산은 이 명령도 636 도 바꾸지 않는다.
- 종료 코드(0 이 아니면 예약 실행기는 시작하지 않는다):
  - 0: 지금 시작할 수 있음.
  - 6: 보류(문서의 `reason`). 판정은 됐다. 1 은 cobra 오류와 루트 실패(`internal/cli/root.go`)의 타입 없는
    코드이고, 3·4·5 는 drain·조회가 다른 뜻으로 쓰므로 쓰지 않는다. 보류를 1 로 내면 `window` 가 없는 옛 dva
    의 실패를 매일 밤 «보류» 로 읽어 조용히 돌지 않게 된다(MON-007 과 같은 실패). 6 은 dva 의 어떤 종료에도
    쓰이지 않는다(2026-12-05 확인). dva 가 정해 내는 코드는 0·1·124 뿐이고(`internal/cli/root.go:205–330`·`:518`
    의 `os.Exit`, `internal/cli/ci_deadline.go:18` 의 `deadlineExitCode`), `:273`·`:278` 의 자식 종료 코드 전달은
    자식을 띄우는 `dva resource run`·`DVA_DEADLINE` 감독에만 있어 자식이 없는 `window` 에는 닿지 않는다. 이 카드
    밑의 트렁크와 636 브랜치의 `internal/`·`docs/` 를 grep 하면 6 은 시험 자료 `internal/cirun/testdata/oci/
    pids.c:22` 의 `_exit(6)` 뿐이다.
  - 2(상태 `rejected`): schedule·policy 를 읽지 못했거나 잘못됨, `CheckPolicy` 나 `EffectiveLimit` 가
    거절함(`config_error`, drain 의 «drain 한 번» 1 과 같은 이유 이름), `--class`·기간 값이 없거나
    잘못됨(`invalid_request`). 플래그 값 검사는 `RunE` 안에서 해 타입 종료로 낸다.
  2·6 은 `requestExit` 로 낸다(문서 하나). 0·2·6 밖의 코드는 판정이 아니라 실패이므로 예약 실행기는 실패로
  기록한다.
- 이름 `window` 는 ADR-0013 의 «창» 이다. `dva ci queue` 묶음 안이므로 예약 프로필 이름은 늘지 않는다.

### 동기 경로와 같이 쓰는 것

TASK-636 과 나눈 일이다(2026-12-04 합의, ADR-0013 1·9절, Consequences «dva 카드 정합»). 이 카드는 636 이
`internal/cirun` 에 둔 함수를 부르고 같은 계산을 따로 두지 않는다. 아래 «636» 의 file:line 은 636 브랜치
`dev/claude/mst/feat/ci-single-flight` 의 커밋 «fix(ci): refuse heavy work only when no start fits its
wait»(2026-12-05, 아직 트렁크 밖)이다. 브랜치는 rebase 되므로 SHA 로 대지 않는다. 트렁크에 들어오며
줄이 바뀔 수 있으므로 구현 때는 이름(`ReadSchedule`·`Gate`·`EffectiveLimit`·`CheckPolicy`·`SampleHost`·
`RequestKey`)으로 다시 찾는다. 636 이 내보낸 넷(`KeyLocation`·`ModeAt`·`NextFocusStart`·
`LongestHeavyRoom`, 아래 «636 이 내보낸 것»)도 이름으로 쓴다. 이 카드의 구현은 636 이 들어온 뒤에
시작한다. 636 은 `--queue --wait <최대> [--schedule <경로>]` 만 맡고 `--wait` 없는 `--queue` 는
TASK-635 를 이름으로 대며 거절한다(`internal/cli/ci.go:304`). 비동기 `--queue`, drain, CPU 몫, 창 질의는
이 카드의 것이다. 636 은 heavy 상한과 ADR-0006 점수 계산을 바꾸지 않는다.

- **schedule 읽기.** 636 `ReadSchedule(path)`(`internal/cirun/schedule.go:81`)다. 파일 검사는
  `resourceadmission.ReadHostFile`(`:82`), `DisallowUnknownFields` 와 값 하나(`:87–95`), 검증
  (`validate`, `:102–177`)을 한다. 기본 경로 환경 변수는 `ScheduleEnv` = `DVA_CI_SCHEDULE`(`:19`)이고,
  시간대 자료는 `time/tzdata` 로 바이너리에 들어 있다(`:12`). policy 에 걸리는 검사는
  `CheckPolicy(aging_interval)`(`:180–185`)이고 drain 도 «drain 한 번» 1 에서 부른다.
- **창 판정.** 636 `Schedule.Gate(now, heavy, limit, host) GateDecision{Start, Mode, Reason}`
  (`:238–284`)다.
  - heavy 는 `focus` 창에서 시작하지 않고, 다른 창에서는 «지금 + limit» 이 다음 `focus` 시작을 넘지 않을 때만
    시작한다. heavy 가 아닌 요청은 경계를 보지 않는다.
  - `load` 창은 «5분 load / CPU 수 < `max_load5_per_cpu`» 를 class 와 상관없이 시작할 때 본다. 스왑은 모든
    창에서 «사용량 < `max_swap_used_bytes`» 다. 읽지 못한 표본(`HostSample.Err`)은 조건 불만족이다.
  - 표본은 636 `SampleHost()`(`:231–234`, `hostload_*.go`)다.
  - limit 는 부르는 쪽이 넘긴다. 꺼냄은 `Schedule.EffectiveLimit(ProfileLimits{Timeout, WaitTimeout})`
    (`:383–391`, 곧 `wait_timeout` + 실행 제한 + `grace`)를 넘기고, lease 를 받은 직후 재확인은 «그 값 −
    `wait_timeout`»(실행 제한 + `grace`)을 넘긴다(«창 경계»). 그래서 drain 은 `grace` 값을 따로 읽지 않는다.
- **중복 열쇠.** 636 `RequestKey`(`internal/cirun/requestkey.go:21–39`)와 `Digest`(`:52–74`)다. 배열과 정규화는
  «요청 기록» 에 옮겨 적었다. 새 내보낸 열쇠 함수는 없다. 요청 입구와 넘김은 `RequestKey{…}` 를 채워
  `Digest()` 를 부르고, Git 풀이만 `KeyLocation` 으로 한다. `env_file` 목록과 설정 파일은 이 카드가 채운다
  («요청 기록» 의 «`env_file`»). «요청 기록» 의 `cat-file -Z` 검사는 이 카드의 것이고 열쇠에는 들지 않는다.
- **drain 의 자리.** drain 본체는 패키지 `cirun` 의 `internal/cirun/drain.go` 에 둔다. 그래야 636 의
  내보내지 않은 flight 함수(`waitLock`·`releaseLock`·`writeFlight`·`readFlight`·`joinFlight`·
  `resolvedProfileDigest`, `internal/cirun/queue.go:320–470`)와 기록 `flightRecord`(`:66–73`), develop
  에도 있는 `lockPath`(`internal/cirun/locks.go:27`)와 `tryLock`(`internal/cirun/os_unix.go:15`,
  `LOCK_NB`)을 그대로 쓴다. 636 에 flight·잠금 함수를 내보내라고 하지 않는다.
  `internal/cli` 는 명령·플래그·문서만 두고 `cirun` 의 drain 함수를 부른다.
- **잠금 순서.** 동기 `--wait` 는 flight(열쇠 K) → 창 판정(`Gate`) → root 의 queue 잠금(`waitLock(…,
  "queue", root)`) → `Run` 안의 입장(lease) 순서로 잡는다(636 `queue.go:216` → `:236` → `:239`·`:244` →
  `Run`). drain 은 flight(열쇠 K) → 입장(lease, drain 이 스스로 잡아 `HeldLease` 로 `Run` 에 넘긴다)이다.
  root 의 queue 잠금은 같은 root 의 동기 요청끼리 줄 세우는 것이고 drain 의 root 는 요청마다 새 작업
  트리라 잡지 않는다. 역순으로 잡는 경로가 없으므로 둘이 서로를 막아 멈추지 않는다.
  drain.lock·`requests/lock` 은 이 순서 밖이다. drain.lock 은 drain 한 번 내내 쥐고 맨 먼저 잡으며,
  `requests/lock` 은 상태 바꿈 한 번만 쥐고 그동안 다른 잠금을 잡지 않는다. drain 의 `Gate`(4.3)는 잠금이
  아니므로 이 순서에 들지 않는다.
- **flight 잠금과 기록.** drain 은 레코드의 열쇠 K 로 636 의 flight 잠금(`waitLock(…, "flight", K)` 이
  `lockPath` 로 만드는 파일, 636 `internal/cirun/queue.go:216`·`:346–347`)을 잡고 같은 기록
  (`flightRecord{State, Receipt, Profile}`, `:66–73`)을 쓴다.
  잠금 디렉터리는 636 과 같은 `HostRoot()/ci` 아래다(`internal/cirun/cirun_report.go:259–268`).
  - drain 은 잠금을 기다리지 않고 잡는다(같은 파일에 `tryLock` 한 번). 잡지 못하면(동기 leader 가 같은 K 를
    실행 중) 요청을 `pending` 그대로 두고 drain 시도 기록에 `flight_busy` 를 남기고 다음 후보로 간다.
  - 잡았으면 636 `joinFlight`(`:417–470`)의 판정으로 받을 수 있는 결과인지 본다. 그 판정은 root 를
    비교하지 않는다. 기록이 `done` 이고, 해석된 프로필 digest·profile·subproject·fresh 가 같고, 상태가
    `succeeded`·`failed` 이고, 끝난 시각이 `arrived` 뒤이고, attestation 전후가 같고, 부른 쪽 root 에서 잰
    digest 가 같고, 다시 만든 열쇠의 `Digest()` 가 기다린 열쇠와 같고, 영수증의 `Attestation.Commit` 이 그
    열쇠의 `Head` 와 같아야 한다(`:422–468`). drain 은 `root` 로 자기 작업 트리를, `arrived` 로 요청
    시각을, `wantKey` 로 K 를 넘긴다.
  - 636 의 마지막 재검사는 `requestKey(ctx, root, …)` 로 열쇠를 다시 만들고, 그 꼭대기는
    `KeyLocation(root)` 다(`requestkey.go:124`). drain 의 root 를 넘기면 꼭대기가 drain 트리가 되어,
    요청자 작업 트리 안의 `env_file` 이 꼭대기 밖 절대 경로로 남는다(`:156`). K 에는 요청자 꼭대기 기준
    상대 경로가 들어 있으므로 그런 요청은 한 번도 합류하지 못한다. 그래서 이 카드의 구현은 패키지 `cirun`
    안에서 `joinFlight` 의 `source KeySource` 인자를 열쇠 함수 `rekey func(Attestation) (RequestKey, error)`
    로 바꾼다(내보내지 않는다). `joinFlight` 는 자기가 잰 `now` 를 그 함수에 넘기고, 돌아온 열쇠의
    `Digest()` 를 `wantKey` 와 견준다. 동기 경로는 `requestKey(ctx, root, opts, source, a)` 를 부르는 함수를
    넘기므로 지금과 같다. drain 은 레코드 값(공통 디렉터리·상대 경로·subproject·profile·head·열쇠에 넣은
    설정 경로·fresh)과 실행 직전에 다시 잰 `EnvFileState` 목록으로 `RequestKey` 를 채우는 함수를 넘긴다.
    비동기 요청은 커밋을 돌리므로 `DirtyDigest` 는 비운다. 이 함수는 «`env_file`» 의 drain 판정이 쓰는
    것과 같다. 그래서 합류 직전 재검사가 `env_file_drift` 판정과 같은 열쇠 비교가 되고, 열쇠의 fresh 도
    레코드 값을 쓰므로 K 와 같다. 다르면 합류하지 않는다. 636 은 돌아온 열쇠의 `Head` 와 영수증의
    `Attestation.Commit` 이 다르면 받지 않으므로(`queue.go:466`) drain 이 레코드의 head 로 채운 열쇠로
    다른 커밋의 결과를 받지 않는다.
  - 시험: 636 `TestJoinFlightKeysTheRequestAgain`(`internal/cirun/queue_test.go:563`)은 새 인자에 맞춰
    부르는 꼴만 바꾸고 단정은 그대로 둔다(다른 `joinFlight` 시험 `:306`·`:609` 도 같다). 곧 동기 경로는
    기다린 쪽 root 에서 열쇠를 다시 만들고, 입력이 바뀌었으면 합류하지 않는다. drain 시험은 요청자 작업
    트리 안에 `env_file` 을 두고, drain root 를 요청자 root 와 다른 작업 트리로 한다. (1) 내용이 같으면
    합류한다. 나누기 전 코드에서는 이 시험이 실패한다. (2) 내용이 바뀌었으면 합류하지 않는다. (3) 커밋된
    설정 파일이 트리 안 다른 파일을 가리키는 링크여도 (1) 처럼 합류한다.
  - `joinFlight` 가 오류를 돌려주면(flight 기록·영수증 읽기, 입력 재측정, 열쇠 만들기) drain 은 실행하지
    않고 요청을 `pending` 그대로 둔다(시도 횟수 그대로). 작업 트리를 지우고 flight 잠금을 놓은 뒤
    `join_check_error` 로 멈추며 종료 코드는 3 이다. flight 파일을 읽을 수 없거나 영수증을 읽을 수 없거나
    깨졌으면 다음 drain 에서도 같은 오류를 내고, 후보는 요청 시각 순이라 그 요청이 대기열 전체를 막는다.
    그래서 다음 후보로 넘어가지 않고 운영자가 그 기록과 영수증을 고치게
    한다(`docs/ci-resource-recovery.md`). JSON 이 아닌 flight 기록은 `readFlight`(`:398–410`)가 빈
    기록으로 돌려주므로 실행이다. 재측정의 일시 오류도 이 멈춤이고 다음 drain 에서 풀린다. 값이 달라졌으면
    `env_file_drift` 판정이 가른다.
  - 받을 수 있으면 실행하지 않는다. 요청은 `pass`·`fail`, 이유 `joined`, 영수증 경로는 그 영수증이고, 시도 횟수에 넣지
    않는다.
  - 그 밖이면 기록을 `pending` 으로 쓰고 실행한다. 영수증 상태가 `succeeded`·`failed` 이고 영수증의
    `Attestation.Commit` 이 레코드의 head 와 같으면 `done` 과 영수증 절대 경로·프로필 digest 로 바꾼 뒤
    잠금을 놓는다(636 `:264–272` 와 같은 꼴과 조건). 같지 않으면 `pending` 그대로 놓아 기다리던 쪽이
    스스로 실행한다. `done` 이면 같은 K 를 기다리던 동기 요청은 이 결과를 받는다.
  - drain 이 K 를 잡은 동안 입장 대기를 하므로, 같은 K 의 동기 요청은 lease 를 쥐지 않고 flight 잠금에서
    기다린다.
- **영수증 경로.** 영수증은 이미 `HostRoot()/ci` 아래다(`internal/cirun/cirun_report.go:259–268`). 그래서
  drain 작업 트리를 지워도 영수증 경로는 남는다.
- **CPU 몫 참가.** 636 의 동기 leader 는 프로필 입장 때 대기열 몫에 참가한다(`cirun.Options.QueueShare`,
  «CPU 몫»). 이 필드는 이 카드가 더하고 636 이 켠다.
- **636 이 내보낸 것.** foundation-devbox-24 와 합의한 이름이다. 커밋 «feat(ci): gate queued runs by
  schedule and share across worktrees» 에는 없었고 «feat(ci): rekey queued joins and export schedule
  lookups» 가 더했다. `LongestHeavyRoom` 은 위 file:line 의 커밋이 `LongestNonFocusSpan` 을 바꾼 것이다.
  - `KeyLocation(ctx, root) (commonDir, top, relPath string, err error)`: 열쇠의 Git 풀이
    (`requestkey.go:93–116`). 요청 입구와 넘김이 `RequestKey{…}` 를 채울 때 쓴다. 열쇠 함수는 따로
    내보내지 않는다.
  - `(*Schedule).ModeAt(now) string`(`schedule.go:287–305`). drain 은 꺼낼 때 창 이름을
    `GateDecision.Mode` 로 얻으므로, `Gate` 를 부르지 않는 벽시계 감시의 시도 기록에만 쓴다.
  - `(*Schedule).NextFocusStart(now) time.Time`(`:310–325`): 7일 앞까지 본다. drain 의
    W(«창 경계»)와 `dva ci queue window` 의 `next_focus_start` 에 쓴다.
  - `(*Schedule).LongestHeavyRoom(from, until time.Time) time.Duration`(`:334–379`): [from, until]
    안의 비-`focus` 시각 t 에서 `NextFocusStart(t)` − t 의 최댓값이다. 이미 들어선 비-`focus` 구간은 `from`
    부터 잰다(실제 시각, DST 반영, `wallInstant` `:198–219` 와 같은 규칙). drain 의 `exceeds_window`
    판정에 쓴다. drain 이 `Windows` 문자열로 따로 계산하지 않는다.
  flight·잠금 함수는 drain 이 패키지 `cirun` 안에 있으므로(«drain 의 자리») 내보내지 않아도 된다.
- 636 이 정할 것: 같은 K 의 끝난 비동기 요청(`fail` 포함)이 있을 때 동기 `--wait` 가 그 결과를 돌려줄지
  다시 돌릴지. 이 카드는 그 판정에 쓸 수 있게 열쇠로 마지막 요청을 찾는 읽기 함수를 내보낸다.

### CPU 몫

ADR-0013 3절(develop d452720f1): 대기열과 예약 실행기가 동시에 낸 작업은 모든 창에서 두 상한을 함께 지킨다. 사람이
직접 낸 실행에는 어느 상한도 걸리지 않는다. 두 상한은 ADR-0006 3항의 점수 규칙에 더해지는 조건이고 그것을
대신하지 않는다. 지금 정책으로는 표현할 수 없다. `capacity` 는 사람 실행까지 묶는 하나의 전역 예산이고 무게는
class 별 둘뿐이며(`internal/resourceadmission/policy.go:18–21`·`:60`), 코어 선언이 없다. 그래서 같은 dva
admission 안에 셋을 더한다. 코어 수 선언, 코어 몫, 점수 몫이다. 판정자는 여전히 `resourceadmission.Acquire`
하나다(ADR-0006 2항, ADR-0013 6절). 코어 선언도 협력적 분류이지 CPU 강제가 아니다(ADR-0006 6항,
`docs/ci-resource-admission.md:21`).

- **코어 몫.** `resourceadmission.QueueCoreShare()` = max(1, ⌊`runtime.NumCPU()` / 2⌋)다(20 이면 10). dva 가
  호스트에서 계산하고 정책 필드로 두지 않는다. 정책은 `DisallowUnknownFields` 이고(`policy.go:52`) 모든 입장이
  함께 읽으므로, 필드를 더하면 같은 호스트의 옛 dva 가 정책을 읽지 못한다. «항상 절반은 아니» 므로 MON-007 에서
  다시 정할 때 이 함수를 바꾸거나 별도 카드에서 정책 필드를 연다.
- **점수 몫.** `QueuePointShare(policy)` = ⌊`capacity` / 2⌋ 다(첫값 4 면 2). 정책 값에서 계산하므로 정책을
  넓히지 않는다. ADR-0006 3항의 첫값은 «총 4점, 실행 최대 3개, heavy 최대 1개이며 heavy 2점/light 1점»
  이다(devenv `config/agents/ci-resource-policy.base.json` 의 `capacity` 4·`max_running` 3·`max_heavy` 1·
  `weights`). 점수 몫이 보장하는 것은 남는 점수와 사람의 light 입장뿐이다. 대기열이 점수를 다 쥐지 못하므로
  사람의 light 실행은 점수가 모자라 막히지 않는다.
- **heavy 자리는 보장하지 않는다.** `max_heavy` 1 은 점수와 따로 heavy 를 한 번에 하나만 들이고, 지금
  프로필은 모두 heavy 다. 그래서 대기열(drain, 동기 leader)이나 예약 실행의 heavy 가 돌고 있으면 그 하나뿐인
  heavy 자리를 쥐고, 사람의 heavy 실행은 그 실행 뒤에서 기다린다. 사람 쪽은 길게는 그 실행의 실행 제한만큼
  기다리거나, 그보다 먼저 자기 admission `wait_timeout`(devenv `dva.yml`: `commit`(`integration`)·`full`·`audit`·`timing`
  5분, `unit-preview`·`test-preview` 1초, `dev` 는 admission 없음)이 지나 입장 대기 시간 초과로 끝난다. 1초 프로필은 heavy 가 돌고 있으면 곧바로
  끝난다. 이 카드는 heavy 자리를 나누지 않는다. 그것은 ADR-0006 3항의 규칙을 바꾸는 일이다. `focus` 창에서는
  대기열의 heavy 가 돌지 않으므로 이 대기는 열린 창과 중간 창(08:00–09:00, 16:00–02:00)에서 생긴다. MON-007
  종료 조건 (c)가 drain·예약 실행이 아닌 5분 프로필의 대기 시간 초과 비율(5% 이하)을 재고 1초 프로필의 것은
  따로 적는다. (c)를 맞추지 못하면 대기 시간 초과가 생긴 창을 적어 그 창의 heavy 처리를 사용자에게 선택지로
  묻는다(이 카드가 정하지 않는다). 근거는 ADR-0013 Consequences «heavy 자리» 와 MON-007 (c)이고, 둘 다 커밋·푸시되어 있다
  (ce-devenv develop 8bf223de8).
- **코어 수 선언.** 코어와 점수는 단위가 달라 서로 환산하지 않고 각자 센다.
  - 프로필: `admission` 블록에 선택 필드 `cores`(양의 정수)를 더한다(`internal/config/ci.go:58–64` 의
    `CIAdmission`). 검사는 class 검사 옆에 둔다(`:154`). `cores` 는 공개 admission 선언이라 그것을 쓴
    프로필만 configuration shape fingerprint 가 바뀐다(`docs/ci-resource-admission.md:66`).
  - `dva resource run`: 선택 플래그 `--cpu <n>`(양의 정수)을 더한다(`internal/cli/resource.go:286–291` 의
    플래그 옆). 대기열 몫에 참가하는 표시 `--queue-share` 도 더한다. `--cpu` 는 `--queue-share` 와 함께만
    받는다(사람 실행에는 상한이 없으므로 선언이 뜻이 없다). 예약 실행기의 dva 프로필이 아닌 단계
    (localisation·bindings)를 `dva resource run --queue-share --class <c> --cpu <n>` 로 감싸는 일은 devenv
    TASK-215 범위 4 다(ADR-0013 1절). 시작 전에 `dva ci queue window` 로 창을 묻는다(«창 질의»).
  - 중첩 입장 거절은 그대로 둔다. `dva resource run` lease 안에서 부른 `dva ci <profile>`(admission 이 있는
    프로필)은 지금처럼 «nested resource admission is unsupported» 로 거절된다(`internal/cirun/cirun.go:97–99`,
    `dva resource run` 안의 `dva resource run` 은 `internal/cli/resource.go:60–62`, ADR-0006 6항 «검증된 상속이
    없는 중첩 admission … fail-closed로 거부»). 그래서 `--queue-share` 는 dva 프로필이 아닌 단계만 감싸고,
    예약 실행기의 dva 프로필은 감싸지 않고 `dva ci <profile> --queue` 로 대기열에 넣는다. drain 은
    `DVA_RESOURCE_SUPERVISED` 가 있으면 시작하지 않는다(«drain 한 번» 1).
  - 선언이 없으면 light 는 1코어, heavy 는 코어 몫 전체다(ADR-0013 3절). 작업마다 선언하므로 가벼운 작업은
    여럿, 무거운 작업은 적게 동시에 돈다(«작업스펙에 따라 조율»). 짧고 가벼운 프로필을 `class: light` 와 작은
    `cores` 로 다시 선언하는 일은 ADR-0013 Consequences «분류의 틈» 대로 이 카드의 후속이다.
- **참가하는 lease.** lease 요청에 `Pool`(`queue`)과 `Cores` 를 더한다. `Acquire` 는 지금 signature 그대로
  두고(`internal/resourceadmission/admission.go:173`) 이 둘을 받는 변형을 새로 둔다. 참가하는 것은 셋이다.
  - drain 이 꺼낸 실행.
  - 636 의 동기 leader: `cirun.Options.QueueShare` 가 참이면 `cirun.Run` 의 프로필 입장이 `Pool`·`Cores`
    를 넘긴다.
  - devenv 예약 실행기의 단계: `dva resource run --queue-share`.
  `Pool` 없는 lease(사람이 낸 `dva ci`, `--queue-share` 없는 `dva resource run`)는 지금의 판정만 받는다.
- **판정.** `Acquire` 의 `pick`(`admission.go:285`)에 조건 둘을 더한다. `Pool` 이 `queue` 인 대기 항목은 둘 다
  맞을 때만 뽑힌다.
  - 코어: `running` 인 `queue` 항목의 `Cores` 합 + 자기 `Cores` ≤ `QueueCoreShare()`.
  - 점수: `running` 인 `queue` 항목의 class 무게(`weights[class]`) 합 + 자기 class 무게 ≤
    `QueuePointShare(policy)`.
  - 기존 판정(`capacity`·`max_running`·`max_heavy`, class 무게)은 모든 항목에 그대로 걸린다.
  - 몫에 막힌 `queue` 항목은 다른 항목을 막지 않는다(«현재 용량에 들어가지 않는 요청은 … 다음 요청을 막지
    않는다», `docs/ci-resource-admission.md:26`). 오래 기다린 heavy 의 용량 예약(`:27`)은 전역 용량 부족에만
    하고, 몫 부족에는 하지 않는다.
- **몫보다 큰 작업.** `Cores` > `QueueCoreShare()` 이거나 class 무게 > `QueuePointShare(policy)` 이면 영원히
  들지 못한다. 내지 않고 까닭을 기록한다(ADR-0013 3절). drain 은 `skipped`(이유 `exceeds_queue_share`, 문서에
  어느 상한인지 `cores`·`points` 를 싣는다)다. `dva resource run --queue-share` 는 입장 전에 오류(2, 같은
  이유)다. 정책 첫값(heavy 2점, 몫 2점)에서는 heavy 하나가 점수 몫을 채우므로, 대기열의 heavy 는 한 번에
  하나다. `max_heavy` 1 때문에 그 하나는 호스트 전체의 heavy 자리이기도 하다(위 «heavy 자리는 보장하지
  않는다»).
- **worker 수.** `queue` lease 의 단계 worker 총량은 min(정책 `worker_limits[class]`(있으면), `Cores`)다.
  나누는 방식은 지금의 프로필 입장과 같다(`internal/cirun/cirun.go:189–193`, 총량을 병렬 단계 수로 나눠
  `DVA_RESOURCE_WORKER_LIMIT`). 그래서 선언한 코어 수가 단계의 worker 수를 묶는다.
- **상태 파일.** 대기 항목 `entry`(`admission.go:18–27`)에 `Pool`·`Cores` 를 `omitempty` 로 더한다. 옛 dva 는
  `json.Unmarshal`(`admission.go:163`)로 모르는 필드를 무시하므로 상태를 읽는다. 다만 옛 dva 가 `pick` 을
  계산하면 몫을 모른다. 그래서 같은 호스트에 두 판이 섞여 도는 동안은 몫이 지켜지지 않을 수 있다.
  `docs/ci-resource-admission.md` 에 같은 호스트의 dva 를 한 판으로 맞추라고 적는다. `dva resource status`
  (`internal/resourceadmission/status.go:23` 의 항목)는 `pool`·`cores` 를 보인다.

### schedule 파일

schedule 은 resource policy 와 다른 파일이다. resource policy 는 `DisallowUnknownFields` 이고 모든 입장이 함께
읽으므로(`internal/resourceadmission/policy.go:52`) 그 스키마를 넓히지 않는다. 형식·읽기·검증의 정본은 636 의
`Schedule`(636 `internal/cirun/schedule.go:30–47`)과 `ReadSchedule`·`validate`(`:81–177`)다. 이 카드는
형식을 다시 정하지 않고, drain 이 쓰는 뜻만 적는다.

- `version`(1), `timezone`(IANA 이름, 예 `Asia/Seoul`), `windows`(`{start, end, mode}`, `HH:MM`, 시작 포함·끝
  제외, `end <= start` 면 다음 날, 하루를 정확히 한 번 덮고 `focus` 가 하나 이상, `:114–151`). 두 번 있는
  시각과 건너뛴 시각의 규칙은 `wallInstant`(`:195–219`)다.
- `mode` 는 `open`(창 조건 없이 시작), `load`(부하 조건을 만족할 때 시작), `focus`(heavy 는 시작하지 않고,
  heavy 가 아닌 요청은 시작)다(`:65–70`).
- `load` 객체(`:34`·`:57–63`): `max_load5_per_cpu` 는 `load` 창에서 시작할 때만, `max_swap_used_bytes` 는 모든
  창에서 본다. 둘 다 미만이어야 시작한다. devenv 값은 ADR-0013 3절의 0.25 와 (resource-guard
  `SWAP_CRITICAL_GIB` − 8) GiB 다.
- 기간 값(Go duration, 모두 0 보다 큼, `:158–165`):
  - `grace`: 중단 유예다. 모든 요청에 같은 값이고 `minScheduleGrace` = `procgroup.TerminateGrace` + 2s 이상이다
    (`:21–23`·`:167–169`). drain 은 이 값을 `EffectiveLimit` 을 거쳐서만 쓴다.
  - `min_wait`: drain 의 입장 대기 한계 W 의 하한이다(«창 경계»). 동기 경로는 쓰지 않는다.
  - `try_wait`: 열린 창 밖 입장 시도 한 번의 대기다. `CheckPolicy` 가 policy 의 `aging_interval` − 2s 이하를
    본다(`:180–185`, ADR-0013 5절의 «aging 첫값보다 짧게» 와 만료 뒤 대기 항목 정리 1s 의 여유).
  - `retry_interval`: 열린 창 밖 입장 시도 사이 간격(벽시계)이다.
  - `watchdog_interval`: 벽시계 감시 간격이다. 30초 이하다(`:170–172`).
  - `retention`: 끝난 레코드 보존 기간이다.
- 정수 `max_attempts`(1 이상, `:173–175`).
- devenv 의 값(02:00–08:00 `open`, 08:00–09:00·16:00–02:00 `load`, 09:00–16:00 `focus`, `Asia/Seoul`)과
  임계값은 ADR-0013 1·3절이 정하고 devenv TASK-215 가 이 파일을 만든다. 그 launchd 설정의 `ExitTimeOut` 은
  `grace` + 작업 트리 제거(30s)보다 길어야 한다. 짧으면 launchd 의 SIGKILL 이 `drain_lost` 를 남긴다.

### drain 한 번

1. 다음 가운데 하나면 아무것도 바꾸지 않고 종료 코드 2 로 끝난다.
   - 환경에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS`·`DVA_FILE`·`DVA_CI_SUPERVISOR`·
     `DVA_RESOURCE_SUPERVISED`·`DVA_CI_PARENT_RUN`(`config.CIParentRunEnv`, `dva ci` 단계 안에서 돈다는 뜻)이
     있음.
   - policy 파일이 없거나 잘못됨, `ReadSchedule` 이 거절함, policy 의 `max_heavy` 가 1 보다 작음,
     `CheckPolicy(aging_interval)` 가 거절함(`try_wait` 이 `aging_interval` − 2s 보다 큼).
   - git 의 `cat-file -h` 에 `-Z` 가 없음(«요청 기록»).
   drain 은 supervisor 로 자신을 넘기지 않는다(`internal/cli/ci.go:85` 의 `DVA_CI_SUPERVISOR` 경로에서 뺀다).
   drain 은 경계를 스스로 정하고 꺼낸 실행에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 를 넘기지 않는다.
   `DVA_FILE` 은 설정을 작업 트리 밖에서 읽게 하므로 받지 않는다. 형식이 잘못된 `DVA_DEADLINE` 은 루트가 명령
   전에 종료 코드 1 로 끝낸다(`internal/cli/root.go`). drain 은 `HostRoot()/drain/` 과
   `HostRoot()/drain/worktrees/` 를 0700 으로 만들고, 둘 다 `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고
   소유자·모드가 맞는지 확인한다.
2. `HostRoot()/drain/drain.lock` 에 배타 flock 을 기다리지 않고 잡는다. 못 잡으면 아무것도 바꾸지 않고 상태
   `already_running`, 종료 코드 0 으로 끝난다. launchd 는 한 label 의 실행을 겹치지 않으므로 이것은 수동 호출과의
   경합이다. 잠금은 실행 내내 잡는다.
3. 이전 drain 의 흔적: 남은 `running` 요청은 결과 `drain_lost`(아래 표)로 처리한다. 작업 트리는 요청이
   아니라 경로로 정리한다.
   - `HostRoot()/drain/worktrees/` 바로 아래의 `^[0-9a-f]{16}$` 이름 디렉터리와 `<h>.claim`·`<h>.claim.tmp`
     파일만 본다. 그 밖의 이름은 건드리지 않는다.
   - `<h>.claim.tmp`(쓰기와 rename 사이에 죽어 남은 임시 파일)는 다음 쓰기가 덮으므로 drain 을 막지 않지만,
     쌓이지 않도록 여기서 drain.lock 아래에서 지운다. 판정에는 쓰지 않고 그 짝 경로의 판정은 `<h>.claim`
     으로만 한다.
   - 경로마다 짝 파일 `<h>.claim`(아래 «작업 트리»)을 읽는다. 짝 파일이 없는 경로는 «작업 트리» 의 흔적
     정리대로 그냥 지운다. 짝 파일이 있으면 claim ID 로 정한다. claim ID 는 비었거나 `^[0-9a-f]{32}$`
     (`ClaimDigest` 와 같은 꼴)여야 하고, 아니면 경로 조합에 쓰지 않고 남긴다.
   - 지울 수 있는 경로는 다음이다. claim ID 가 비었다(입장 전에 죽음). `resourceadmission` 의 `Liveness` 가
     `Ended` 다. claim 이 없다(`errors.Is(err, fs.ErrNotExist)`: `Complete` 가 지웠거나 `sweepUnheldClaims`·
     `dva resource recover` 가 보관함으로 옮김, `internal/resourceadmission/liveness.go`).
   - 다만 claim 이 없을 때는 그 claim 의 복구 영수증(`<claim dir>/<claim ID>.recovery-receipt`,
     `releaseClaim`, `internal/resourceadmission/liveness.go`)을 본다. 운영자가 끝났는지 모르는 실행을
     받아들였으면(`RecoverUnknown`, `internal/resourceadmission/recovery.go`) 남은 프로세스가 그 트리에 쓸 수
     있기 때문이다. 이 판정은 `resourceadmission` 에 새로 내보내는 함수로 둔다. 그 함수의 약속:
     - 영수증이 없으면(`fs.ErrNotExist`, 예 `Complete` 는 영수증 없이 claim 을 지운다) 지울 수 있다.
     - `O_NOFOLLOW` 로 열고 현재 사용자 소유의 일반 파일이며 모드가 0400 인지 본다(`releaseClaim` 이 쓴 뒤
       0400 으로 바꾸므로 0600 만 받는 `openPrivateRegular`·`readRecoveryFile` 은 쓰지 않는다). 64 KiB 상한
       안에서 읽는다(claim 은 8192, 증거는 16384 바이트까지라 base64 와 봉투를 더해도 넘지 않는다). 묶음을
       풀어 `schema` 가 `dva-resource-recovery/1` 인지 보고, 그 안의 `evidence_base64` 를 JSON 으로 풀되
       `workload_state` 만 읽고 모르는 필드를 허용한다(`DisallowUnknownFields` 로 `UnknownRecoveryEvidence` 에
       풀면 스윕·`recover` 영수증이 모두 오류가 되어 트리가 묶인다).
     - 증거의 `workload_state` 가 `"unknown"` 이면(`UnknownRecoveryEvidence`) 남긴다. 다른 증거(스윕·`recover`
       의 `RecoveryEvidence`, `workload_ended`)면 지울 수 있다.
     - 그 밖의 읽기·풀기 오류는 남기고, 그 오류를 drain 시도 기록의 이유로 남긴다.
   - 남긴 경로는 운영자가 지운다(`docs/ci-resource-recovery.md` 에 적는다). 지울 수 있는 경로는 «작업 트리» 의
     지우기로 작업 트리를 지우고 짝 파일을 지운다. 짝 파일만 있고 경로가 없어도 같은 지우기로 등록을 지운다.
     그 밖의 경로는 둘 다 남긴다. 곧 `Liveness` 가 `Ended` 가 아닌 claim(`NeedsOperator` 포함,
     `sweepUnheldClaims` 가 quarantine 으로 보는 claim)과 `Liveness` 의 그 밖의 읽기 오류다.
   - `drain_lost` 로 `pending` 에 되돌린 요청은 이 drain 의 후보다. 보존 기간이 지난 끝난 레코드를 지운다. 짝
     파일은 레코드가 아니므로 레코드를 지워도 남는다.
4. 되풀이: 호스트 표본을 읽는다. 스왑이 상한 이상이거나, 지금 창이 `load` 이고 부하가 상한 이상이면 어떤
   후보도 시작할 수 없으므로 `load_high` 로 멈춘다. `focus` 창은 heavy 만 보류하므로 drain 전체를 멈추지
   않는다. `pending` 요청을 요청 시각 순으로 하나씩 후보로 본다. 후보마다 이 순서다.
   0. 그 요청의 작업 트리 경로가 남아 있으면(3 이 남긴 경로나 이 drain 이 지우지 못하고 남긴 경로)
      `pending` 그대로 두고 drain 시도 기록에 이유 `worktree_retained` 를 남기고 다음 후보로 간다.
   - 거르기: 레코드에 남은 class·코어 수·입장 대기·실행 제한(요청 때의 짐작값이나 앞 drain 의 4.2 값, 4.2
     값이 앞선다)으로 4.3 의 조건을 먼저 본다. 맞지 않으면 작업 트리를 만들지 않고 넘긴다. 다만 그 값으로
     heavy 가 `exceeds_window`(«창 경계») 이면 넘기지 않고 4.1 로 간다(넘기면 4.3 판정에 닿지 못해
     `pending` 으로 남는다). 이것은 거르기일 뿐이다. 맞으면 4.1→4.2→4.3 을 다시 한다(head 설정이나
     `ci-budgets.yml` 이 다를 수 있다). 거르기는 4.0 뒤, 4.1 앞에 한다. 그래서 둘 다 걸리면 4.0 의
     `worktree_retained` 만 남는다. 거르기로 넘긴 후보도 4.3 에서 맞지 않은 것과 같은 이유로 drain 시도
     기록을 남긴다(같은 이유가 이어지면 늘리지 않는 규칙도 같다).
   1. 작업 트리를 만든다(아래 «작업 트리»). 공통 디렉터리나 head 에 닿을 수 없거나 만든 트리가
      sparse-checkout 이면 `skipped` 다. 그 밖에 git 이 만들지 못하면 일시 오류일 수 있으므로 `unknown`(이유
      `worktree_add_failed`, 시도 횟수에 넣음)이다. 이 `unknown` 은 `running` 을 거치지 않고 «결과 대응» 의
      `unknown` 규칙(시도 횟수 +1, 상한이면 끝남)을 따르고, 4.4 의 `unknown` 처럼 이 drain 에서 다시 후보로
      보지 않는다. 짝 파일을 쓰지 못하면 `store_error`(5)다. 실패한 `add` 가 남긴 경로와 짝 파일은 다음 후보로
      가기 전에 «작업 트리» 의 지우기로 지운다(claim ID 가 비어 지울 수 있다).
   2. 설정을 읽어 프로필·class·코어 수·입장 대기·실행 제한을 정한다(아래 «cirun 변경» 의 설정 읽기, «입장» 의
      class, «CPU 몫» 의 코어 수 선언). 실패, `admission` 블록 없음(`admission_required`), 꺼내지 않는 프로필,
      작업 트리에 없는 입력(아래 «작업 트리»), 몫보다 큰 작업(`exceeds_queue_share`)은 `skipped` 다. `skipped`
      면 다음 후보로 가기 전에 작업 트리와 짝 파일을 지운다. class·코어 수·입장 대기·실행 제한은 요청과 head 마다
      레코드에 남긴다.
   3. heavy 이고 4.2 의 값으로 `exceeds_window`(«창 경계») 이면 작업 트리와 짝 파일을 지우고
      `skipped`(이유 `exceeds_window`)로 끝내고 다음 후보로 간다. 아니면 지금 시각으로 «창 경계» 의 꺼냄
      조건을 본다. 작업 트리와 설정 읽기에 든 시간은 실행 예산에 넣지 않는다(조건을 이 뒤의 시각으로
      보므로). 맞지 않으면 작업 트리를 지우고 `pending` 으로 두고 다음 후보로 간다. 이유(창 판정의 보류
      까닭이나 `window_boundary`)는 drain 시도 기록에 남는다. 같은 이유가 이어지면 기록을 늘리지 않고
      마지막 줄의 횟수와 시각만 바꾼다. 시도 기록은 요청마다 최근 20 줄까지다.
   4. 맞으면 «동기 경로와 같이 쓰는 것» 의 flight 잠금을 K 로 잡는다. 잡지 못하면 작업 트리를 지우고
      `flight_busy` 로 다음 후보로 간다. 받을 수 있는 `done` 기록이 있으면 작업 트리를 지우고 그 결과를
      받는다(`joined`). 합류 판정이 오류면 작업 트리를 지우고 잠금을 놓고 `join_check_error` 로 멈춘다.
      아니면 꺼내(`running`) 입장·실행하고 결과를 기록한 뒤 flight 기록을 고치고 잠금을 놓고 4 의 처음으로
      간다. 이 drain 의 4.4 실행이 `unknown` 으로 `pending` 에 되돌린 요청은 이 drain 에서 다시 후보로
      보지 않는다(3 의 `drain_lost` 는 후보다). 다음 시도는 다음 drain 이다.

   맞는 후보가 없으면 `idle`(대기 없음)이나 `deferred`(대기는 있으나 맞는 것 없음, `focus` 창의 heavy 포함)로
   멈춘다.
   - 다음이 있었고 멈춘 상태의 종료 코드가 0 이면(`load_high`·`contended`·`idle`·`deferred`·
     `self_quarantined`) 상태는 `worktree_retained` 다. 곧 3 에서 남긴 경로, 이 drain 이 지우지 못하고 남긴
     작업 트리(quarantine 으로 일부러 남긴 트리는 들지 않는다), 4.0 에서 건너뛴 후보다. 멈춘 원래 상태는
     멈춤 문서의 `stop_reason` 에 남는다(운영자가 남은 트리를 봐야 한다). 종료 코드가 0 이 아닌 상태는
     그대로다.
   - 멈춤 문서는 남긴 경로마다 (경로, 이유)를 `retained` 에 싣는다. 살아 있는 레코드가 없는 경로(예
     `drain_lost` 가 `max_attempts` 에 닿음)의 영수증 읽기 오류도 여기서 보인다.
   - 입장 대기 한계·재확인 거절·시도 사이나 재확인의 부하·스왑 초과·`busy` 로 요청을 되돌리면 같은 요청을
     곧바로 다시 꺼내지 않고 멈춘다. 부하·스왑 초과면 `load_high`, 나머지는 `contended` 다. 첫 단계 전 감시
     취소(«창 경계»)도 `contended` 다.
   - 다른 프로세스의 quarantine 으로 막히면 `quarantine_blocked` 로 멈춘다.
   - 합류 판정(`joinFlight`)이 오류를 돌려주면 `join_check_error` 로 멈춘다(4.4).
   - 이 drain 이 방금 자기 실행을 quarantine 했으면 다음 후보를 보지 않고 `self_quarantined` 로 멈춘다. drain
     프로세스가 아직 살아 있어 다음 heavy 입장이 그 claim 에 막히기 때문이다
     (`internal/resourceadmission/liveness.go`). drain 이 끝나면 다음 drain 의 3 이 그 claim 을 다시 판정한다.
5. 출력은 멈춘 상태와 처리 건수, 그리고 `QueueCoreShare()`·`QueuePointShare(policy)`·`runtime.NumCPU()`
   다(MON-007 이 몫을 다시 정할 근거). 종료 코드:
   - 0: `load_high`·`idle`·`deferred`·`contended`·`already_running`·`self_quarantined`.
   - 3: `quarantine_blocked`·`join_check_error`·`worktree_retained`. 운영자 복구가
     필요하다(`docs/ci-resource-recovery.md`).
   - 4: `signaled`(6).
   - 2: `config_error`(1, «입장» 의 그 밖의 입장 오류).
   - 5: `store_error`(레코드·짝 파일 저장 오류). 문서를 내기 전의 저장소 오류도 5 다.
   요청의 실행 결과는 종료 코드에 넣지 않는다. 0·1 밖의 코드는 새 타입 종료 오류(`drainExit`)로 낸다. 루트의
   종료 처리(`internal/cli/root.go`)는 지금 `resourceChildExit`(`internal/cli/resource.go`)를 `--json` 실패
   출력(`emitFailureJSONFor`, `"exit_code": 1` 고정) 전에 `os.Exit` 한다. drain 은 0·2·3·4·5 종료에서 멈춤
   문서(상태·처리 건수·`exit_code`)를 표준 출력에 하나 낸다. 그래서 실패 봉투는 나오지 않는다
   (`output.StdoutHasDocument`). `drainExit` 는 그 문서를 낸 뒤 그 코드로 끝난다. 1 은 루트가 명령 전에
   끝내는 오류(형식이 잘못된 `DVA_DEADLINE`, cobra 인자 오류)와 타입 없는 내부 오류뿐이다. 1 일 때는 멈춤
   문서를 내지 않고 루트의 실패 처리(`--json` 이면 실패 봉투)를 따른다.
   - 전역 `--dry-run` 은 잠금만 잡고, 작업 트리를 만들지 않고, 창·부하 판정과 후보 목록을 보인다. 레코드에
     남은 class·입장 대기·실행 제한이 있는 후보는 그 값으로 꺼냄 조건을 보인다. 없는 후보는 작업 트리 없이
     알 수 없으므로 `limit_unknown` 으로 보인다.
   - `--dry-run` 에서 3 의 흔적 판정은 읽기만 한다. 실제 실행이 지울 경로는 지운 것으로 보고, 실제 실행이
     남길 경로만 `retained` 에 싣고, 그 때문에 바뀔 멈춤 상태를 `stop_reason` 과 함께 보인다(실제 실행과 같은
     결과를 보이도록). 상태·lease·작업 트리·flight 기록을 바꾸지 않는다.
6. drain 이 SIGTERM·SIGINT·SIGHUP 을 받으면(`dva ci` 와 같은 집합, `internal/cli/ci.go`) 실행 중 요청을
   취소한다. 첫 단계 전이면 `pending` 으로 되돌리고, 뒤면 `unknown` 이다. «cirun 변경» 의 정리 판정대로 lease
   를 끝내거나 quarantine 하고, quarantine 이 아니면 작업 트리를 지우고, flight 잠금과 drain 잠금을 놓고
   `signaled` 로 끝난다.

### 입장

drain 이 lease 를 직접 잡는다(`resourceadmission.Acquire` 의 «CPU 몫» 변형, `Pool` 은 `queue`). `cirun` 의 입장
receipt(`admission_observe.go`)를 쓰지 않으므로 drain 의 대기 만료가 MON-007 이 세는 `timed_out` 입장 기록과
섞이지 않는다.

- 꺼내지 않는 프로필: OCI 단계나 `child_ci` 단계가 있는 프로필은 `skipped`(이유 `unsupported_admission`)다.
  지금 DVA 는 이 프로필에 admission 선언을 거절하므로(`validateCIProfile`) 보통 요청 때 `admission_required`
  로 먼저 걸린다. 이 줄은 head 설정이 다를 때를 닫는다.
  - 컨테이너는 docker 데몬 안에 살고(`internal/cirun/ociexec/docker.go`), `child_ci` 자식의 단계는 새 프로세스
    그룹에서 돌아(`procgroup.Start`) lease 에 프로세스 증거가 남지 않는다. 그래서 drain 이 죽으면 claim 이
    자동으로 풀리는데 실행은 남는다. 이 프로필을 대기열에 넣으려면 먼저 lease 에 그 증거를 남기는 일이 따로
    필요하다.
  - 이 제외가 닫지 못하는 틈이 있다. 보통 단계가 admission·`host_slot` 없는 `dva ci` 를 부르면 그 자식의
    단계도 새 프로세스 그룹이라 lease 에 남지 않는다. 지금의 프로필 입장도 같은 한계다.
- class 는 프로필 `admission.class` 다(`internal/config/ci.go:154`, `heavy`·`light`). `host_slot` 단계가 있으면
  class 는 `heavy` 여야 하고 policy 의 `max_heavy` 가 1 이어야 한다(`internal/cirun/host_slot_bridge.go` 와 같은
  조건). 아니면 `skipped`(이유 `host_slot_policy`)다.
- 우선순위는 프로필 선언과 상관없이 `background` 다. 입장 대기 한계는 «창 경계» 의 W 다.
- aging(ADR-0013 5절):
  - 열린 창: 입장 시도는 W 기한의 `Acquire` 한 번이다. W 는 `aging_interval` 을 넘을 수 있고, 그동안 대기
    항목은 aging 으로 우선순위가 오른다. 그 창은 사용자가 유휴 시간으로 정한 시간이므로 받아들인다.
  - 열린 창 밖: 입장 시도 한 번은 `try_wait`(≤ `aging_interval` − 2s) 기한의 `Acquire` 다. 만료되면 대기
    항목이 지워지고 `retry_interval`(벽시계) 뒤 새 항목으로 다시 시도하며, 처음 시도부터 W 가 지나면 요청을
    되돌린다. 그래서 drain 의 대기 항목은 `QueuedAt` 이 `try_wait` 보다 오래되지 않고 `aging_interval` 에
    닿지 않으므로, 오래 기다린 요청이 사람의 대화형 입장을 앞지르지 않는다.
  - 열린 창 밖의 시도마다 먼저 스왑과 창 판정(지금 창이 `load` 면 부하 포함, heavy 면 B)을 본다. 부하·스왑이
    넘으면 요청을 되돌리고 `load_high` 로, 창 판정이 거절하면(예 `focus` 창에 들어선 heavy) 되돌리고
    `contended` 로 멈춘다. 아직 실행을 시작하지 않았으므로 «시작할 때만 본다» 와 맞다.
  - 대기 항목 스키마의 바꿈은 «CPU 몫» 의 `Pool`·`Cores` 뿐이다. 같은 호스트의 옛 dva 바이너리도 같은
    순위를 계산한다(`internal/resourceadmission/admission.go` 의 `score`·aged heavy 예약).
- lease 를 받으면 곧바로 짝 파일에 claim ID 를 채우고(«작업 트리» 의 짝 파일), 그 다음 레코드에 쓴다
  (`requests/lock` 아래, `cirun.Run` 앞). 짝 파일이 먼저인 것은 작업 트리를 지킬 근거가 짝 파일이기 때문이다.
  둘 중 하나라도 쓰지 못하면 lease 를 끝내고(`Complete`) 작업 트리를 지우고 요청을 `pending` 으로 되돌리고
  `store_error`(5)로 끝난다. 요청을 되돌리는 쓰기도 실패하면 다음 drain 의 3 이 `drain_lost` 로 처리한다. 그 뒤
  «창 경계» 의 재확인을 하고, 거절되면 lease 를 끝내고(`Complete`) 요청을 되돌린다.
- `QuarantineBlockedError` 는 운영자가 복구할 때까지 되풀이되는 호스트 상태다. 요청을 시도 횟수 그대로
  되돌리고 drain 을 멈춘다.
- 대기열 상한(`dev/codex/mst/feat/bounded-resource-queue` 가 들어가면 그 `ErrQueueFull`)과 «policy 가 기존
  상태와 다름» 오류(다른 실행이 옛 policy 로 lease 를 잡고 있음)는 경합으로 보고 다음 시도까지 기다린다. 이
  오류는 지금 문자열뿐이므로(`internal/resourceadmission/admission.go:275`) 이름 붙은 오류 `ErrPolicyMismatch`
  를 더해 `errors.Is` 로 가린다. 그 밖의 입장 오류(policy 읽기 등)는 요청을 되돌리고 종료 코드 2 로 끝난다.

### cirun 변경

- `cirun.Options`(`internal/cirun/cirun_report.go`)에 필드 셋을 더한다. CLI 로 열지 않는다.
  - `HeldLease`: drain 만 쓴다. drain 이 잡은 `*resourceadmission.Lease` 와 그 class·코어 수, 그리고 입장에 쓴
    policy 다(`Lease` 는 디렉터리·ID·잠금만 들고 있고 `worker_limits` 는 policy 에 있다).
  - `Request`: drain 만 쓴다. 영수증에 남길 요청 정보다.
  - `QueueShare`: 636 의 동기 leader 가 켠다. 프로필 입장이 «CPU 몫» 의 `Pool`·`Cores` 로 입장하고 worker
    총량을 코어 수로 묶는다.
- `HeldLease` 가 있으면 `cirun.Run` 은 프로필 입장을 하지 않고, 프로필 입장 경로가 lease 에 하는 일을 그
  lease 에 한다(`internal/cirun/cirun.go`).
  - 문맥에 `resourceCleanupTracker{lease}` 를 넣어 단계 프로세스 그룹이 lease 에 증거로 남게 한다
    (`internal/cirun/resource_cleanup.go`).
  - «CPU 몫» 의 worker 총량과 `DVA_RESOURCE_WORKER_LIMIT` 를 같은 방식으로 적용한다. `Options.WorkerEnvironment`
    는 drain 도 `dva ci` 처럼 `CARGO_BUILD_JOBS`·`RUST_TEST_THREADS` 가 소유 환경에 있는지로 채운다
    (`internal/cli/ci.go`).
  - 단계 환경에 `DVA_RESOURCE_SUPERVISED=1` 을 넣는다.
  - lease 를 끝내거나 quarantine 하지는 않는다. 대신 정리 확인 여부(`isUncertain`)를 `cirun.Run` 이 돌려주는
    `Report` 의 새 필드 `CleanupUncertain` 으로 돌려준다. drain 은 그 값이 참이면 `Quarantine()`, 거짓이면
    `Complete()` 를 부르고, quarantine 이면 작업 트리를 지우지 않는다.
  - 영수증의 `admission` 에는 결과 `held` 와 claim ID 를 남긴다(정리 미확인이면 `quarantined`).
- `host_slot` 단계: `HeldLease` 의 heavy lease 가 그 슬롯이다. `resolveHostSlotBridge` 와 TASK-621 파일 슬롯
  (`acquireHostSlot`, `internal/cirun/cirun_steps.go`)을 둘 다 건너뛴다. 꺼낼 때 class·`max_heavy` 를 이미
  확인했다(«입장»).
- 단계 안에서 부른 `dva ci`·`dva resource run` 이 admission 이나 `host_slot` 을 쓰면 지금의 바깥 lease 아래와
  같이 거절되어 `fail` 이 된다. 거절 문구는 «nested resource admission is unsupported»
  (`internal/cirun/cirun.go:98`, `dva resource run` 은 `internal/cli/resource.go:61`)와 «nested host_slot
  resource admission is unsupported»(`internal/cirun/host_slot_bridge.go:51`·`:61`)다. 단계 안의
  `dva ci --queue` 는 «입구» 의 2 가 거절한다. 단계 단위 입장과 양보(`dev/claude/mbp/fix/step-granular-admission`)가
  들어가도 `HeldLease` 실행은 양보·재입장하지 않는다.
- 영수증 `Report` 에 `request` 객체(요청 ID, 요청 root, head, 시도 번호)를 더한다. `MarshalJSON` 과
  `UnmarshalJSON` 의 wire 구조체(`internal/cirun/cirun_report.go`)에 `omitempty` 로 넣는다. 옛 바이너리는
  `json.Unmarshal` 이 모르는 필드를 무시하므로 읽을 수 있다. `cirun.Run` 이 영수증을 쓰기 전에 오류로
  돌아오면(옵션·설정 검증 등) 영수증이 없다. 그때 레코드의 영수증 경로는 비고 이유에 오류가 남는다.
- `Report.Root` 는 지금처럼 실행 root(drain 작업 트리 안의 경로)다. 잠금·`receiptActive`·`parentRun`·reuse
  cache·fingerprint·`RepositoryLocalID` 의 뜻은 그대로다. 요청자는 결과를 요청 레코드의 영수증 경로로 찾는다
  (요청 입구와 `dva ci queue show`·`list --all` 이 보인다). `dva ci history` 의 root 별 이력
  (`history_analysis.go`·`history_summary.go`)에는 요청 root 로 drain 실행이 나오지 않는다. 이것은 이 카드의
  범위 밖이다.
- 설정 읽기: drain 은 `dva ci` 와 같은 순서로 읽는다(`internal/cli/ci.go`: `loadConfig(config.ForCI())`,
  `ciSubprojectDeclared(c, "", subproject)` 로 요청의 subproject 확인, `ResolveCIProfile`,
  `newOwnedConfigEnvironment`, `envIncompleteError`).
  - subproject 는 `Options.Subproject`, fresh 는 `Options.Fresh`(요청의 fresh 또는 프로필의 `fresh`)로
    넘긴다. 요청에는 `--project` 가 없으므로 자식 설정을 읽는 `ciOwner` 는 쓰지 않는다. 시작 디렉터리는
    `<작업 트리>/<상대 경로>` 이다.
  - `loadConfig` 는 처음 읽은 설정을 패키지 전역 `cfg` 에 두고 다음 호출에 그대로 돌려준다
    (`internal/cli/root.go`). 그래서 drain 은 전역을 쓰지 않고, 후보마다 «요청 기록» 의 `config.Load(…,
    config.FromFile(config.DiscoverFile(…)))` 를 새로 부르는 함수를 쓴다. drain 프로세스의 현재 디렉터리는
    바꾸지 않는다. `DiscoverFile` 은 위로 `/` 까지 올라간다. drain 은 `DVA_FILE` 도 받지 않는다(«drain 한
    번» 1).
  - `EvalSymlinks(c.FilePath())` 나 덮어쓰기·`modules:` 파일을 푼 경로가 `EvalSymlinks(<작업 트리>)` 안이
    아니면 `skipped`(이유 `config_outside_head`)다.
  - `DiscoverFile` 이 돌려준 경로가 `filepath.Join(EvalSymlinks(<작업 트리>), <레코드의 설정 파일 경로>)` 와
    다르면 `skipped`(이유 `config_drift`)다. 두 쪽 모두 앞부분만 링크를 푼 경로이고 파일 이름은 글자 그대로다
    (`findConfig` 는 `filepath.Abs` 만, `ConfigFileInDir` 는 `filepath.Join` 만 한다,
    `internal/config/load.go`·`config.go`). 그래서 `HostRoot()` 가 링크 아래여도, 커밋된 `svc/dva.yml` 이 트리
    안 다른 파일을 가리키는 링크여도 같다.
  - drain 은 `EvalSymlinks(<작업 트리>)` 를 꼭대기로도, 시작 디렉터리의 앞부분으로도 쓴다(`HomeDir` 가 링크
    아래여도 `filepath.Rel` 이 꼭대기 안 경로를 밖으로 보지 않게). 디렉터리가 아니라 파일을 푸는 것은 head
    에 커밋된 `dva.yml` 이 밖을 가리키는 심볼릭 링크일 수 있어서다. 작업 트리 조상의 `dva.yml` 이 실행
    root·프로필이 되지 않게 하기 위해서다.
  - 사용자 수준 설정과 `ci-budgets.yml`(`internal/config/ci_budget.go`)은 drain 프로세스의 환경에서 읽는다.
    요청자의 환경은 복사하지 않는다(비밀이 섞일 수 있다). 그래서 devenv 의 launchd 설정은 `HOME`·`PATH`·
    `XDG_CONFIG_HOME` 을 사용자 로그인 세션과 같게 준다(devenv TASK-215). drain 은 그 세 값을 drain 시도
    기록에 남긴다.

### 작업 트리

- 경로는 `HostRoot()/drain/worktrees/<sha256(공통 디렉터리) 앞 16자>` 다. 요청 root 로 정하지 않는다. 열쇠가
  root 를 담지 않아 합쳐진 요청의 root 는 처음 요청자의 것일 뿐이기 때문이다.
  - 같은 저장소의 요청은 같은 경로를 쓰고 실행 root 는 그 아래 상대 경로다. 그래서 실행 root 별 reuse
    cache(`internal/cirun/ci_reuse.go` 의 `sha256(root)` 디렉터리)가 저장소·상대 경로마다 하나로 남고 어느
    작업 트리가 요청했든 다시 맞는다. 다만 `outputs` 를 선언한 단계는 출력 상태를 확인하므로(`loadReuse`)
    작업 트리를 지운 뒤에는 다시 맞지 않는다.
  - 그 대신 남긴 경로 하나(«drain 한 번» 3)는 그 저장소의 모든 요청(작업 트리·상대 경로·프로필과 상관없이)을
    4.0 에서 `worktree_retained` 로 묶는다. 남긴 경로는 운영자가 지울 때까지 그 저장소의 실행을 막는다.
  - drain 은 한 번에 하나라 경로가 겹쳐 쓰이지 않는다.
- 만들기: 먼저 짝 파일(아래)을 claim ID 없이 쓴다. 그 뒤 `git -c core.hooksPath=/dev/null --git-dir=<공통
  디렉터리> worktree add --force --force --detach <경로> <head>` 를 부른다. 공통 디렉터리는 요청 때 남긴
  것이고, 환경은 `GIT_*` 를 뺀 것이며, 요청자 저장소의 `post-checkout` 훅을 돌리지 않는다.
  - 이 경로는 drain 만 쓰므로 `--force` 두 번으로 죽은 drain 이 남긴 같은 경로의 등록(없어졌거나 잠긴 것)을
    덮는다(`git help worktree` 의 `--force`). 그래서 남은 등록이 다음 요청을 `skipped` 로 만들지 않는다.
  - 요청자의 작업 트리가 이미 회수되어도 공통 디렉터리가 있으면 만든다. 공통 디렉터리나 head 에 닿을 수
    없으면 `skipped`, 그 밖의 실패는 `unknown`(이유 `worktree_add_failed`)이다(«drain 한 번» 4.1).
- 새 작업 트리는 공통 디렉터리의 설정을 읽고, `worktree add` 가 주 작업 트리의 `info/sparse-checkout`·
  `config.worktree` 를 옮겨 올 수 있다. 그래서 만든 뒤 작업 트리에서 `config --type=bool core.sparseCheckout` 이
  참이면 작업 트리를 지우고 `skipped`(이유 `sparse_checkout`)다. head 의 파일이 빠진 트리라 단계가 `fail` 로
  고정될 수 있기 때문이다.
- partial clone 의 빠진 객체나 LFS 내용은 checkout 이 내려받는다. launchd 환경에서 내려받지 못해 `add` 가
  실패하면 위의 `worktree_add_failed` 이고 `max_attempts` 안에서만 다시 본다. LFS 포인터 파일이 내용 대신
  남아 단계가 잘못 실패하지 않도록 `add` 에 다음을 준다.
  - `-c filter.lfs.required=true`: smudge 를 하지 못하면 checkout 이 실패한다.
  - `-c filter.lfs.smudge="git-lfs smudge -- %f"`·`-c filter.lfs.process="git-lfs filter-process"`: 설정의
    `--skip-smudge` 를 덮는다.
  `GIT_LFS_SKIP_SMUDGE` 는 `GIT_*` 를 뺀 환경이라 들어오지 않는다. LFS 를 쓰지 않는 저장소에는 영향이 없다.
- 작업 트리에 없는 입력: 새 작업 트리에는 git 이 무시하는 파일과 서브모듈 내용이 없다. 그런 입력이 필요한
  요청은 단계가 실패해 `fail` 로 고정되지 않도록 꺼내기 전에 `skipped` 로 가린다.
  - head 에 `.gitmodules` 가 있으면 이유 `submodules` 다. 서브모듈을 쓰는 단계를 가리지 못하므로
    `.gitmodules` 가 있는 head 를 모두 건너뛰는 것은 의도다.
  - `env_file` 은 drain 작업 트리에 없다(흔히 gitignore 되어 head 에 없다). 그래서 drain 은 레코드의 요청자
    위치에서 다시 재고 읽는다. 다시 잰 (L, `EnvFileState`) 목록이 레코드와 다르면 이유 `env_file_drift` 다
    («요청 기록» 의 «`env_file`»). 요청 때 있던 필수 파일이 없어지면 있음이 바뀐 것이라 역시 `env_file_drift` 다.
  - head 에 없는 꼭대기 안 설정 입력은 요청이 이미 `ignored_input` 으로 돌려보냈다.
  - 단계가 읽는 그 밖의 무시된 파일은 가리지 못한다. 그런 단계의 실패는 `fail` 이고, 요청자는 `--rerun` 이
    아니라 무시된 입력을 없애는 것으로 고친다.
- 짝 파일: `worktree add` 앞에 `HostRoot()/drain/worktrees/<h>.claim`(claim ID, 공통 디렉터리, 요청 ID, 0600)을
  claim ID 없이 쓰고, lease 를 받으면 `cirun.Run` 앞에 claim ID 를 채워 rename 으로 바꾼다.
  - 임시 파일 `<h>.claim.tmp` 는 `O_CREAT|O_TRUNC|O_NOFOLLOW`(`O_EXCL` 아님)로 연다. 쓰기와 rename 사이에 죽어
    남은 임시 파일이 다음 쓰기를 막지 않게 한다. rename 이 일어나지 않았으므로 `<h>.claim`(이나 그 없음)이
    정본이다.
  - 쓰지 못하면 짝 파일이 없는 작업 트리를 만들지 않는다. lease 를 받은 뒤 채우지 못하면 lease 를
    끝내고(`Complete`) 작업 트리를 지우고 요청을 `pending` 으로 되돌리고 종료 코드 5 로 끝난다.
  - 정리를 확인하고 작업 트리를 지운 뒤에만 짝 파일을 지운다. 레코드는 지금 시도만 담고 보존 기간에
    지워지므로, 남긴 작업 트리를 지킬 근거는 레코드가 아니라 이 파일이다.
- 지우기: 실행이 끝나 `cirun.Run` 이 돌아오고 lease 를 놓은 뒤 `git --git-dir=<공통 디렉터리> worktree remove
  --force --force <경로>` 로 지운다(잠긴 등록도 지운다).
  - 경로가 이미 없으면 git 이 거절할 수 있으므로 그때는 등록을 남기고 다음 만들기의 `--force --force` 가 덮게
    한다.
  - 공통 디렉터리가 사라졌거나, 경로가 있는데 git 이 지우지 못하면(`git worktree add` 중에 죽어 `<경로>/.git`
    이 없거나 잘린 반쯤 만든 트리는 `remove` 의 검사에 걸린다) 지울 수 있는 경로만 직접 지운다. 지울 수 있는
    경로는 «drain 한 번» 3 과 같다(claim ID 가 비었거나, `Liveness` 가 `Ended` 이거나, claim 이 없음). 이
    drain 이 방금 `Complete` 로 놓은 lease 의 claim 도 없는 claim 이다.
  - 직접 지우기는 `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고 `HostRoot()/drain/worktrees/` 바로 아래인지
    확인한 뒤, 그 아래 디렉터리에 소유자 쓰기 권한을 더하고(심볼릭 링크는 따르지 않는다, 읽기 전용 Go 모듈
    캐시 같은 0555 디렉터리) `os.RemoveAll` 로 지운다. 등록은 다음 만들기의 `--force --force` 가 덮게 둔다.
    지웠으면 그 뒤 짝 파일을 지운다.
  - 그래도 지우지 못하면 경로와 짝 파일을 모두 남긴다. 그 저장소(공통 디렉터리)의 요청은 4.0 에서
    `worktree_retained` 로 보인다. `add` 는 비지 않은 경로를 어느 옵션으로도 덮지 않으므로 이 지우기가 없으면
    그 저장소의 요청이 4.0 에 영영 걸린다. 전역 `git worktree prune` 은 부르지 않는다.
- 이전 drain 의 흔적 정리는 `HostRoot()/drain/worktrees/` 아래 경로만 다룬다. 남길지는 짝 파일의 claim ID
  로 정한다(«drain 한 번» 3). quarantine 이거나 운영자가 필요하면(죽은 drain 의 프로세스 그룹이 남았을 수 있다,
  `sweepUnheldClaims`) 지우지 않고 남긴다. 그 경로를 쓰는 저장소의 요청은 꺼내지 않고 건너뛴다(«drain 한 번»
  4.0, `pending` 그대로). quarantine 이 복구된 뒤의 drain 이 지운다. 짝 파일을 `worktree add` 앞에 쓰므로
  짝 파일이 없는 경로는 git 에 등록되지 않았고 띄운 프로세스도 없다. 그 경로는 git 없이 지우기의 직접 지우기
  (`Lstat` 확인 포함)로 지운다.

### 창 경계

ADR-0013 1·2·5절을 따른다. 창 판정은 636 `Schedule.Gate`(«동기 경로와 같이 쓰는 것») 하나로 하고, 이 절의
식은 그 답(`Start`, `Mode`, `Reason`)과 636 `(*Schedule).NextFocusStart(지금)` 이 주는 다음 `focus` 시작 B 만 쓴다. 이 절에서 L 은
`Schedule.EffectiveLimit`(636 `schedule.go:383–391`) = admission `wait_timeout` + 실행 제한 + `grace`
이고, R = L − `wait_timeout` = 실행 제한 + `grace` 다.

- «heavy» 는 «입장» 의 class 가 `heavy` 인 요청이다.
- 경계 B 는 `NextFocusStart(지금)`, 곧 지금 뒤 처음 시작하는 `focus` 창의 시작(7일 앞까지)(devenv 값이면 다음 09:00 KST)이다. heavy 에만 쓰고, 끊는
  곳도 B 하나다. `open`·`load` 창의 끝(08:00·02:00)은 경계가 아니다. 부하 조건은 시작할 때만 본다.
- 실행 제한은 해석된 프로필 `Timeout` 이다. `dva.yml` 의 `timeout` 이 없으면 `ci-budgets.yml` 에서 채운다
  (`internal/config/ci_budget.go` 의 `resolveCIBudget`). 프로필 검증이 양수만 받으므로
  (`internal/config/ci.go:194` 의 `parsePositiveCIDuration`) dva 프로필에는 ADR-0013 2절의 «선언된 실행
  제한이 없는 작업» 이 생기지 않는다. 그래도 해석된 값이 0 이면 `skipped`(이유 `exceeds_window`)로 내지 않는다.
- 꺼냄 조건(«drain 한 번» 4.3): 둘 다 맞아야 한다.
  - `Gate(지금, heavy, L, SampleHost())` 의 `Start` 가 참이다(ADR-0013 2절의 «선언된 입장 대기 한계 + 실행
    제한 + 중단 유예»). heavy 는 그래서 «지금 + L ≤ B» 이고, heavy 가 아닌 요청은 B 를 보지 않는다. `focus`
    창의 heavy, `load` 창의 부하 초과, 모든 창의 스왑 초과는 여기서 걸린다. 거절이면 `Reason` 이 drain 시도
    기록의 이유다.
  - heavy 면 아래 W 로 «지금 + W + R ≤ B» 다. `min_wait` 이 `wait_timeout` 보다 길면 `Gate` 만으로는 이것이
    보장되지 않으므로 drain 이 따로 본다. 맞지 않으면 이유 `window_boundary` 다.
- heavy 의 max(L, `min_wait` + R)이 `(*Schedule).LongestHeavyRoom(지금, 지금 + 7일)` 보다 길면 그 사이
  어느 시각에 시작해도 다음 `focus` 시작 전에 끝나지 않으므로 `skipped`(이유 `exceeds_window`)다(devenv
  값이면 16:00 에서 다음 09:00 까지 17시간). 비동기 요청에는 기다림 기한이 없고(보존 기간은 끝난 기록에만
  걸린다), 7일은 636 동기 경로의 최소 지평과 같아 요청을 오래 세워 두지 않고 정해진 답을 낸다. 창의 벽시계
  시각은 날마다 같지만 실제 길이는 DST 로 바뀐다. 가을에 시계를 되돌리는 밤의 구간은 한 시간 길므로, 그
  밤에만 맞는 heavy 한계는 그 밤 7일 전부터만 꺼낼 수 있고 다른 날에는 `exceeds_window` 다. 이것은 의도한
  동작이며 시험으로 고정한다(636 `TestScheduleFocusLookahead` 처럼 `America/New_York` 2026-10-31 밤).
  비교는 «더 길면» 이다. 꼭 같으면 구간 시작 순간에만 꺼낼 수 있어 `pending` 으로 남을 수 있다(의도함).
  636 의 동기 `--wait` 도 같은 함수로, L 이
  `LongestHeavyRoom(지금, 지금 + max(--wait, 7일))` 보다 긴 heavy 프로필을 «cannot start before its wait
  ends» 로 바로 거절한다(636 `internal/cirun/queue.go:134–147`).
- 입장 대기 한계 W(ADR-0013 5절의 «명시적 대기 한계»). 지금 창은 `GateDecision.Mode` 다.
  - 열린 창: W = max(`wait_timeout`, `min_wait`, B − 지금 − R). 시도는 «입장» 의 `Acquire` 한 번이다.
  - 열린 창 밖: W = max(`wait_timeout`, `min_wait`)다. 시도는 «입장» 의 `try_wait`·`retry_interval`
    되풀이다.
  - heavy 는 꺼냄 조건의 둘째 줄로 «지금 + W + R ≤ B» 가 보장된다. 열린 창이면 W 는 그래서 셋째 항이다.
  - `focus` 창의 heavy 는 창 판정이 보류하므로 입장을 시도하지 않는다(대기 한계 0).
  - 동기 경로의 대기 한계는 636 의 `--wait` 이다. `min_wait` 은 drain 만 쓴다.
- lease 를 받은 직후 재확인: `Gate(지금, heavy, R, SampleHost())` 다(스왑, `load` 창이면 부하 포함). 이
  순간이 실행의 시작이므로 입장 대기는 끝났고 R 만 남는다. 거절되면 lease 를 끝내고 요청을 되돌린다
  («입장»).
- 벽시계 감시: heavy 실행만 감시한다. `watchdog_interval` 마다 벽시계를 읽어 B 를 넘었으면 실행을 취소하고, 그 시도 기록에 그때 창 `ModeAt(벽시계)` 를 남긴다.
  - Go 의 타이머는 단조 시계라 macOS 잠자기 동안 멈출 수 있어 타이머만 믿지 않는다.
  - `DVA_DEADLINE` 으로 끊지 않는다(그 결과는 `timed_out` 이다, `docs/ci-budget.md`).
  - B 에서 끊긴 실행은 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007 종료 조건 (a)). full 은 8–17분
    걸린다(`decisions/621-host-slot-serialization.md`).
  - heavy 가 아닌 실행은 `focus` 창에도 돌므로 끊지 않는다. 프로필 실행 제한이 그 상한이다.

### 결과 대응

`cirun.Run` 의 영수증 상태와 drain 단계의 결과를 요청 상태로 옮긴다. «시도» 는 시도 횟수에 넣는지다.

| 결과 | 요청 상태 | 시도 |
| --- | --- | --- |
| 영수증 `succeeded` | `pass` | 넣음 |
| 영수증 `failed` 이고 상태가 `failed`·`timed_out` 인 단계가 있음(단계 제한 초과도 시험 실패다), 단 아래 줄 제외 | `fail` | 넣음 |
| 영수증 `failed` 이고 실패 단계가 모두 프로세스를 띄우기 전에 실패함(`launch_failed`, 예 `BeginLaunch` 의 1초 상태 잠금 경합) | `unknown` | 넣음 |
| 영수증 `failed` 인데 그런 단계가 없음(내부 오류, `canceled` 단계뿐) | `unknown` | 넣음 |
| `cirun.Run` 이 영수증 없이 오류로 돌아옴 | `unknown`(이유는 그 오류) | 넣음 |
| 영수증 `timed_out`(`HeldLease` 라 프로필 실행 제한뿐이다) | `unknown` | 넣음 |
| 영수증 `stale`(실행 중 입력이 바뀜) | `unknown` | 넣음 |
| 영수증 `canceled`, 첫 단계 시작 뒤(drain 이 신호를 받음) | `unknown` | 넣음 |
| 벽시계 감시가 heavy 실행을 B 에서 끊음 | `unknown`(이유 `window_boundary`) | 넣음 |
| 이전 drain 이 남긴 `running`(이유 `drain_lost`) | `unknown` | 넣음 |
| 같은 K 의 받을 수 있는 `done` 기록(동기 실행의 결과) | 영수증대로 `pass`·`fail`(이유 `joined`) | 넣지 않음 |
| 같은 K 의 flight 잠금을 동기 leader 가 잡음 | `pending` 그대로, 다음 후보(`flight_busy`) | 넣지 않음 |
| 합류 판정(`joinFlight`)이 오류를 돌려줌 | `pending` 그대로, drain 멈춤(`join_check_error`, 종료 3) | 넣지 않음 |
| 영수증 `skipped`(SkipReason `no-applicable-steps`, `internal/cirun/cirun.go`) | `skipped`(이유는 그 SkipReason) | 넣지 않음 |
| `busy`(이름 붙은 `locks:` 를 다른 실행이 잡음) | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 첫 단계 전 취소, 입장 대기 한계, 창 판정 거절(시도 사이·재확인) | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 시도 사이나 재확인의 부하·스왑 초과 | `pending` 으로 되돌리고 drain 멈춤(`load_high`) | 넣지 않음 |
| `worktree add` 가 공통 디렉터리·head 도달 밖의 이유로 실패(이유 `worktree_add_failed`) | `unknown` | 넣음 |
| 만든 작업 트리가 sparse-checkout(이유 `sparse_checkout`, 작업 트리는 지운다) | `skipped` | 넣지 않음 |
| `QuarantineBlockedError` | `pending` 으로 되돌리고 drain 멈춤(`quarantine_blocked`) | 넣지 않음 |
| lease 를 받은 뒤 짝 파일·레코드 쓰기 실패 | `pending` 으로 되돌리고 drain 멈춤(`store_error`) | 넣지 않음 |
| «입장» 의 그 밖의 입장 오류(policy 읽기 등) | `pending` 으로 되돌리고 drain 멈춤(`config_error`) | 넣지 않음 |
| 공통 디렉터리·head 에 닿을 수 없음, head 의 프로필 없음·잘못됨, 설정·환경 불완전, `admission_required`, `config_outside_head`, `config_drift`, `submodules`, `env_file_drift`, `exceeds_window`, `unsupported_admission`, `host_slot_policy`, `exceeds_queue_share` | `skipped`(이유) | 넣지 않음 |
| 이 drain 의 `Quarantine()` | 그 요청은 결과대로, drain 멈춤(`self_quarantined`) | — |

`launch_failed` 를 가리려면 단계 보고(`StepReport`, `internal/cirun/cirun_report.go`)에 프로세스를 띄우기 전
실패를 표시하는 필드(`launch_failed`, `omitempty`)를 더한다. `BeginLaunch`·`startProcess` 의 오류 경로
(`internal/cirun/resource_cleanup.go`)가 그 표시를 남긴다.

`unknown` 은 시도 횟수가 `max_attempts` 미만이면 같은 요청 ID 로 `pending` 에 돌아가고, 닿으면 끝난 상태
`unknown` 이다. 결과는 영수증 경로·이유와 함께 레코드에 남고, 영수증의 `request` 와 레코드가 서로를 가리킨다.

### 그 밖

- MON-007 최초 기록에서 background `full` 94건 중 26건이 5분 `wait_timeout` 뒤 timed_out 이었다. drain 이 열린
  창에서 대기 한계를 늘리고 열린 창 밖에서는 aging 에 닿지 않는 짧은 시도를 되풀이하는 이유다.
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는 대상의
  `integration-ci-verifier` 가 head 일치로 판정한다(ADR-0013 7절).
- 중첩 입장 거절(`internal/cirun/cirun.go:97`)은 프로필에 admission 이 있으면 걸린다.
  - 모드가 `required` 면 정책이 없어도 거절한다. 빈 값도 `required` 로 동작한다. `when-policy-configured` 를
    글자 그대로 쓴 경우만 정책 없는 경로로 빠지기 때문이다(`internal/cirun/cirun.go:94`,
    `docs/ci-resource-admission.md:59`).
  - `when-policy-configured` 이고 자식 환경에 정책이 없을 때만 그 앞의 `not_configured` 경로를 탄다.
  - drain 은 `HeldLease` 로 이 경로를 쓰지 않는다. 단계가 부르는 admission `dva ci` 가 이 경로로 빠지지 않도록
    drain 은 쓴 policy 경로를 단계 환경의 `DVA_RESOURCE_POLICY` 로 넣는다(`--policy` 로만 받아도,
    `internal/cli/resource_policy_path.go`).
- 문서: 입구·조회는 `docs/ci-queue.md`(636 이 만드는 문서)에, drain·CPU 몫은
  `docs/ci-resource-admission.md` 에, 남긴 트리를 지우는 운영자 절차는 `docs/ci-resource-recovery.md` 에
  적는다. schedule 파일 형식은 636 이 적는 곳을 가리킨다. CHANGELOG `[Unreleased]` 에는 예약 이름 `queue` 를
  `### Changed` 의 `**Breaking.**` 항목(«이름과 자리»)으로, `admission.cores`·`dva resource run --queue-share`·`--cpu` 를 `### Added` 로 적는다.

관련: devenv ADR-0013, devenv TASK-215, devenv TASK-220, devenv MON-007, dva TASK-636,
`decisions/621-host-slot-serialization.md`, `docs/ci-resource-admission.md`, `docs/ci-resource-recovery.md`,
`docs/ci-budget.md`.

## Completion Criteria

- [ ] 비동기 입구와 그 플래그·거절 순서가 문서에 적힌다 | verify: `rg -q -F 'dva ci <profile> --queue' docs/ci-queue.md`
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue list' docs/ci-queue.md`
- [ ] 창 질의 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue window' docs/ci-queue.md`
- [ ] `dva ci queue window` 는 636 의 `cirun.ReadSchedule`·`CheckPolicy`·`EffectiveLimit`·`Gate`·`SampleHost` 로만 판정하고, schedule·policy 파일과 호스트 표본 밖의 것을 읽지 않고 아무것도 바꾸지 않으며, 시작 가능 0·보류 6·schedule·policy·인자 오류 2 를 문서와 함께 낸다 | verify: human — 코드 검토와 창 질의 시험의 실행 기록을 확인한다
- [ ] `dva resource run` lease 안의 admission `dva ci <profile>` 은 지금처럼 중첩 입장으로 거절된다 | verify: human — 중첩 입장 시험의 실행 기록을 확인한다
- [ ] 요청 조회 명령이 문서에 적힌다 | verify: `rg -q -F 'dva ci queue show' docs/ci-queue.md`
- [ ] drain 의 CLI·종료 코드가 문서에 적힌다 | verify: `rg -q -F 'dva ci queue drain' docs/ci-resource-admission.md`
- [ ] 대기열의 코어 몫과 점수 몫이 문서에 적힌다 | verify: `rg -q -F 'QueueCoreShare' docs/ci-resource-admission.md`
- [ ] 프로필의 코어 수 선언이 문서에 적힌다 | verify: `rg -q -F 'admission.cores' docs/ci-resource-admission.md`
- [ ] `dva resource run` 의 대기열 몫 참가와 코어 수 선언이 문서에 적힌다 | verify: `rg -q -F -e '--cpu' docs/ci-resource-admission.md`
- [ ] 기다림 끝의 넘김이 문서에 적힌다 | verify: `rg -q -F 'queue_wait_ended' docs/ci-queue.md`
- [ ] 둘째 기다림 명령이 없다(요청 ID 로 기다리는 하위 명령을 두지 않음) | verify: human — `dva ci queue --help` 의 하위 명령이 `list`·`show`·`window`·`drain` 뿐이고 `dva resource --help` 에 `wait` 가 없음을 확인한다
- [ ] `queue` 가 `status`·`logs` 옆의 예약 프로필 이름이다(`internal/config/ci.go` 의 두 검사) | verify: `rg -q -F '"queue"' internal/config/ci.go`
- [ ] 프로필 이름 `queue` 의 거절이 CHANGELOG `[Unreleased]` 에 호환을 깨는 변경으로 적힌다 | verify: `rg -q 'Breaking.*queue' CHANGELOG.md`
- [ ] `--wait` 없는 `--queue` 는 어떤 프로필 단계도 시작하지 않고 supervisor 로 넘기지 않으며, 레코드는 `statedir.HostRoot()` 아래에 잠금과 rename 으로 쓰인다 | verify: human — 단위 시험의 실행 기록을 확인한다(시험은 대기열·CI·사용자가 돌린다)
- [ ] 플래그 모양 오류(`--queue=false`, `--queue` 없는 `--wait`·`--head`·`--rerun`, `--queue` 와 `--lookup`·`--dry-run`·`--plan`·`--static-only`·`--project`, `--wait` 와 `--head`·`--rerun`)는 문서 없는 1 이고, `DVA_FILE`·중첩 표시는 `invalid_request`(2), `--head` 없이 추적 파일이 바뀐 작업 트리는 `dirty_worktree`(2), `admission` 블록이 없는 프로필은 `admission_required`(2)이며, root 는 현재 디렉터리에서 찾은 설정 파일의 디렉터리다 | verify: human — 입구 시험의 사례와 실행 기록을 확인한다
- [ ] 같은 열쇠의 살아 있는 요청과 끝난 결과는 새 요청을 만들지 않고, `--rerun` 은 열쇠마다 1회뿐이며, 같은 저장소의 다른 작업 트리에서 같은 커밋·상대 경로·프로필을 요청하면 같은 요청 ID 를 받고 실행은 한 번이고, `--fresh` 요청은 fresh 가 아닌 요청과 다른 열쇠이고, 대문자 head 는 소문자 head 와 같은 열쇠이고, `${VAR}` 나 꼭대기 밖 파일로 `env_file` 목록이 다르거나 같은 위치의 `env_file` 내용(무시된 `.env` 포함)이 다르면 다른 열쇠이며, 열쇠의 fresh 는 `--fresh` 또는 프로필 `fresh` 이고, 열쇠는 636 `RequestKey{…}`·`KeyLocation`·`Digest()` 로 만들어(이 카드에 따로 계산·새 열쇠 함수가 없음) 깨끗한 작업 트리에서 v2 배열의 sha256 과 같다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] drain 은 같은 K 를 동기 leader 가 잡고 있으면 `flight_busy` 로 넘기고, 636 의 받는 판정에 자기 작업 트리와 요청 시각(`arrived`), 그리고 레코드 값과 다시 잰 `env_file` 목록으로 만든 열쇠를 넘겨(패키지 안에서 재검사의 열쇠 함수를 부른 쪽이 주게 나눔) 받을 수 있는 `done` 기록이면 실행하지 않고 `joined` 로 받고(`joinFlight` 의 `source` 를 열쇠 함수로 바꾸고, 레코드의 열쇠 설정 경로로 열쇠를 만들며, 636 `TestJoinFlightKeysTheRequestAgain` 의 단정을 지키고, 요청자 트리 안 `env_file` 과 다른 drain root 로 합류·비합류·설정 링크 시험을 더함) 판정이 오류면 작업 트리를 지우고 잠금을 놓고 `join_check_error`(종료 3)로 drain 을 멈추며, 자기 실행 뒤 `done` 과 영수증 절대 경로를 써 같은 K 의 동기 요청이 그 결과를 받는다, drain 본체는 패키지 `cirun` 의 `internal/cirun/drain.go` 에서 636 의 내보내지 않은 flight 함수와 `tryLock` 을 쓰며(636 에 flight·잠금 함수 내보내기를 요구하지 않음), 잠금은 flight → 창 판정 → root 의 queue 잠금 → `Run` 의 입장 순서로만 잡는다 | verify: human — 코드 검토와 비동기·동기 합침 시험의 결과를 확인한다
- [ ] `--queue --wait` 가 기다림 한계에 닿으면 넘김이 요청을 넣거나 같은 열쇠의 요청을 찾아 그 ID 를 보이고(`queue_wait_ended`, `handoff`), 더러운 작업 트리 등 넘김 거절이면 ID 없이 까닭을 보이며, 어느 쪽이든 종료 코드는 1 이다 | verify: human — 넘김 시험의 사례와 실행 기록을 확인한다
- [ ] `list`·`show` 는 설정을 읽지 않고 상태·lease·작업 트리를 바꾸지 않으며, `show` 는 회수된 작업 트리의 요청도 ID 로 찾고, 없는 ID 는 2(`unknown_request`), 저장소 오류는 5 를 타입 종료로 낸다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [ ] drain 은 636 의 `ReadSchedule`·`Schedule.Gate`·`EffectiveLimit`·`CheckPolicy`·`ModeAt`·`NextFocusStart`·`LongestHeavyRoom` 만 쓰고(창·시간대·유효 한계 계산을 따로 두지 않음), `--schedule`·`DVA_CI_SCHEDULE` 로 schedule 을 받으며, `CheckPolicy` 가 거절하면(`try_wait` 이 `aging_interval` − 2s 보다 큼) 2 로 끝난다 | verify: human — 코드 검토와 설정 검증 시험의 결과를 확인한다
- [ ] drain 은 환경 변수(`DVA_FILE`·`DVA_CI_SUPERVISOR`·`DVA_RESOURCE_SUPERVISED`·`DVA_CI_PARENT_RUN` 포함)·policy·schedule 오류나 `max_heavy` < 1 이면 아무것도 바꾸지 않고, 두 번째 drain 은 `already_running` 이며, 멈춤 상태(`self_quarantined` 포함)와 종료 코드가 위와 같고, 멈춤 문서의 `exit_code` 가 종료 코드와 같고, 요청 입구도 1·2·5, `list`·`show` 도 2·5 를 타입 종료로 내며, `--dry-run` 은 상태·lease·작업 트리·flight 기록을 바꾸지 않는다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [ ] 대기열 lease(drain, `QueueShare` 동기 leader, `dva resource run --queue-share`)는 `running` 인 대기열 lease 의 코어 수 합 + 자기 코어 수 ≤ ⌊논리 CPU / 2⌋(최소 1)이고 class 무게 합 + 자기 class 무게 ≤ ⌊`capacity` / 2⌋ 일 때만 입장하고, 기존 `capacity`·`max_running`·`max_heavy` 판정도 그대로 받으며, 몫에 막혀 기다리는 항목은 뒤의 항목을 막지 않고, 사람의 light 입장은 점수 몫 때문에 막히지 않으며(heavy 자리는 `max_heavy` 1 이라 보장하지 않음), 코어 수는 `admission.cores`·`--cpu` 이거나 없으면 light 1·heavy 코어 몫 전체이며, `--cpu` 는 `--queue-share` 없이 거절되고, 어느 몫보다 큰 작업은 `exceeds_queue_share` 이며, 대기열 lease 의 worker 총량은 코어 수를 넘지 않고, 옛 dva 가 새 대기 항목을 읽는다 | verify: human — 입장 시험의 결과를 확인한다
- [ ] drain 의 입장은 `background` 이고 class 는 `admission.class` 이며, 열린 창 밖의 대기 항목은 `try_wait` 보다 오래 남지 않고 시도 사이 `retry_interval` 을 두며 W(`wait_timeout`) 뒤 되돌리고, 열린 창에서는 W 까지 한 번 기다린다 | verify: human — 입장 시험의 결과를 확인한다
- [ ] `HeldLease` 실행은 프로필 입장·host_slot 입장을 하지 않고, 영수증에 `request` 와 `held` 입장을 남긴다 | verify: human — drain 실행 영수증 1건과 시험 결과를 확인한다
- [ ] `HeldLease` 실행의 단계 프로세스 그룹이 lease 에 증거로 남고 worker 총량이 적용되며, 정리 미확인이면 drain 이 lease 를 quarantine 하고 작업 트리를 남긴다(신호로 멈출 때도) | verify: human — 정리 미확인 시험과 lease 상태를 확인한다
- [ ] head 설정에 `admission` 블록이 없으면 `admission_required`, OCI·`child_ci` 프로필은 `unsupported_admission`, 조건이 안 맞는 `host_slot` 프로필은 `host_slot_policy` 로 `skipped` 다 | verify: human — 프로필 분류 시험의 결과를 확인한다
- [ ] claim ID 가 실행 전에 레코드와 짝 파일에 남고, 이전 drain 의 흔적 정리가 짝 파일의 claim 상태에 따라 작업 트리를 지우거나 남기며, 남긴 경로의 요청은 `pending` 그대로다(레코드가 지워진 뒤에도) | verify: human — 충돌 복구 시험의 결과를 확인한다
- [ ] `busy`·대기 한계·창 판정 거절 뒤 drain 이 같은 요청을 다시 꺼내지 않고 멈춘다 | verify: human — 경합 시험의 결과를 확인한다
- [ ] `focus` 창은 heavy 만 보류해 heavy 가 아닌 요청은 꺼내고, `load` 창의 부하 초과와 모든 창의 스왑 초과는 drain 을 `load_high` 로 멈추며, heavy 의 꺼냄 조건은 `Gate` 에 L = `EffectiveLimit`(`wait_timeout` + 실행 제한 + `grace`)을 넘기고 W = max(`wait_timeout`, `min_wait`, 열린 창이면 B − 지금 − R)로 «지금 + W + R ≤ B» 를 따로 보며(아니면 `window_boundary`), 재확인은 R = 실행 제한 + `grace` 로 하고, 벽시계 감시는 heavy 를 B 에서만 끊고 heavy 가 아닌 실행은 끊지 않으며, `exceeds_window` 는 max(L, `min_wait` + R)를 `LongestHeavyRoom(지금, 지금 + 7일)`(이미 들어선 비-`focus` 구간은 지금부터 잼)과 견주어 정하고, DST 로 한 시간 긴 밤에만 맞는 한계는 그 밤 7일 전부터만 꺼내며, 거르기는 그런 후보를 넘기지 않아 4.3 에서 `skipped`(`exceeds_window`)로 끝난다(New York 2026-10-31 시험) | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
- [ ] 결과 대응 표의 모든 줄과 `max_attempts` 처리가 구현된다 | verify: human — 결과 대응 시험의 결과를 확인한다
- [ ] drain 작업 트리가 모든 결과 뒤 지워지고, 정리는 `HostRoot()/drain/worktrees/` 아래만 건드리며 quarantine 된 요청의 트리는 남긴다 | verify: human — 임시 저장소 시험의 결과를 확인한다
- [ ] 죽은 drain 이 남긴 작업 트리 등록과 반쯤 만든 트리(짝 파일 쓰기 뒤, `worktree add` 중·뒤), git 이 지우지 못하는 트리(claim 이 비었거나 `Ended` 이거나 놓여 없는 것, 읽기 전용 디렉터리 포함)가 다음 요청을 `skipped` 로 만들거나 `pending` 에 묶지 않고, 남긴 경로의 요청은 `worktree_retained` 를 기록하고 drain 은 `worktree_retained`(3)로 멈추며, `workload_state` `unknown` 으로 복구된 claim 의 트리와 영수증을 읽지 못한 트리는 지우지 않되 스윕이 놓은 claim(기계 증거 영수증)·운영자 `recover`(`RecoveryEvidence`) 영수증이나 영수증 없는 claim 의 트리는 지우고, 영수증의 `schema` 가 다르거나 64 KiB 를 넘으면 남기고, `--dry-run` 은 실제 실행이 남길 경로만 `retained` 에, 그에 따른 `stop_reason` 을 읽기만 해서 보이고, 남은 `<h>.claim.tmp` 가 다음 짝 파일 쓰기를 막지 않고, 3 에서 남기거나 이 drain 이 지우지 못하고 남기거나 4.0 에서 건너뛴 뒤 0 으로 멈출 상태는 `worktree_retained` 와 `stop_reason`·`retained` 가 되되 이 drain 의 quarantine 으로 일부러 남긴 트리만 있으면 `self_quarantined` 그대로이며, 꼴이 틀린 claim ID 와 이름이 다른 항목은 지우지 않고 남은 `<h>.claim.tmp` 는 지우며, 실패한 `add`·`skipped` 의 트리는 다음 후보 전에 지워지고, `list` 는 요청마다 마지막 시도 이유를 보이고, `docs/ci-resource-recovery.md` 가 남긴 트리를 지우는 운영자 절차를 적으며, `worktree add` 의 일시 실패는 시도 횟수 안의 `unknown` 이다 | verify: human — 충돌 복구 시험의 결과를 확인한다
- [ ] drain 작업 트리 경로는 공통 디렉터리로 정해지고, sparse-checkout 이 켜진 작업 트리는 `sparse_checkout` 으로 `skipped` 이며, LFS 내용을 받지 못한 `add` 는 `worktree_add_failed` 다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 root 가 head 의 디렉터리가 아니거나 요청이 찾은 설정 파일이 head 에 없으면 `ignored_input` 이고, drain 이 찾은 설정 파일이 레코드의 글자 경로와 다르면(조상의 `dva.yml`) `config_drift` 로 `skipped` 이되 링크 아래의 `HostRoot()` 와 커밋된 설정 링크는 `config_drift` 가 아니며, 요청자 작업 트리에 없는 필수 env 파일은 요청이 `env_incomplete`(2)로 거절하고(내용의 올바름은 보지 않는다), 한 입력이 여러 규칙에 걸리면 정한 순서를 따르며, `cat-file -Z` 답의 `blob` 만 있음이고 `tree`·`commit`·`submodule` 은 없음이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 작업 트리 밖 설정(`config_outside_head`, 설정·덮어쓰기·모듈 파일의 심볼릭 링크 포함)·서브모듈·`env_file` 의 (L, `EnvFileState`) 목록의 차이(`env_file_drift`: 선언·`${VAR}` 풀이가 달라진 목록, 어느 쪽으로든 바뀐 있음, 요청자 작업 트리가 회수되어 없어진 파일, 바뀐 내용 sha256, `--head` 요청 포함)는 실행 전에 `skipped` 이고, 목록이 같으면 drain 은 레코드의 요청자 설정 디렉터리에서 `env_file` 을 읽어 실행하며(무시된 `.env` 는 `ignored_input` 이 아님), 레코드에는 `env_file` 내용이나 사본 없이 sha256 만 남고, head 에 없는 꼭대기 안 설정 입력(끌어낸 덮어쓰기 파일·모듈 파일, 스테이지만 한 파일, 무시된 심볼릭 링크와 경로 중간의 무시된 디렉터리 링크 포함, `--follow-symlinks` 로 본 head 기준)은 요청이 레코드 없이 `ignored_input` 으로 돌려주되 커밋된 디렉터리 링크를 거친 head 의 입력은 받아들이고, 열쇠는 `RequestKey{…}` 와 `KeyLocation`·`Digest()` 로만 만들고, 입력 검사는 열쇠를 만들기 전에 합쳐질 요청에도 매번 돌고 중복 규칙과 `--rerun` 상한은 잠금 안에서 다시 보며 검사에서 끝난 요청은 `--rerun` 몫을 쓰지 않으며, 프로세스를 띄우기 전 실패한 단계(`launch_failed`)만 있는 결과는 `unknown` 이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 요청과 drain 은 저장소 밖(`/` 포함)에서도 `git cat-file -h` 로 `-Z` 를 시험하고, 없으면 요청은 플래그 모양·환경 검사 뒤 설정 찾기·root·head 검증 전에 2(`config_error`), drain 은 아무것도 바꾸지 않고 2 로 끝난다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 입구의 종료 코드(환경·root·head 검증 실패 2 `invalid_request`, `dirty_worktree` 2, `admission_required` 2, 설정 오류 2, 플래그 모양 오류와 내부 오류 1 은 문서 없음)와 꼭대기 밖 설정 거절(심볼릭 링크를 푼 경로)이 위와 같다 | verify: human — 요청 시험의 결과를 확인한다
- [ ] 보존 기간이 지난 끝난 레코드는 drain 이 지운다 | verify: human — 단위 시험의 실행 기록을 확인한다

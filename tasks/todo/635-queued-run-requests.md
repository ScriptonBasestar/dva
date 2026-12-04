---
id: TASK-635
title: "ci: record CI run requests and drain them under a host window"
type: feature
priority: P1
effort: L
exec-tier: strong
status: todo
created: 2026-12-04
---

## Summary

개발 장비의 에이전트는 테스트를 시작하지 않는다(devenv ADR-0011). 미룬 테스트를 돌릴 유휴 실행은 입력 유휴
45분을 기다리다 거의 돌지 못한다(devenv MON-007 최초 기록: 2026-12-04 기준 83시간 미실행). 사용자는
2026-12-04 에 «에이전트는 테스트를 대기열에 넣고 기다리지 않고, 대기열이 heavy 1슬롯으로 실행» 하는 방향과
시간대 창(02:00–08:00 KST 실행, 09:00–16:00 KST 금지, 그 밖에는 부하 조건)을 정했다. 정본 결정은 devenv
TASK-215 가 쓸 ADR-0013 이다.

지금 DVA 에는 실행을 «요청만 기록» 하는 명령이 없다. `dva resource run` 과 `admission` 을 선언한 `dva ci`
프로필은 입장을 기다린 뒤 그 자리에서 실행한다. `admission` 을 선언하지 않은 프로필과, `mode:
when-policy-configured` 인데 정책이 없는 호스트의 프로필은 입장 없이 곧바로 실행한다
(`docs/ci-resource-admission.md`). 어느 경로도 실행 없이 요청만 남기지 않는다. 이 카드는 명령 넷을 더한다. devenv
가드가 이 이름을 글자 그대로 판정하므로(devenv TASK-220, TASK-215 범위 3) 이름을 바꾸면 가드도 같이 바꾼다.

1. **요청 기록** `dva resource request <profile> --root <절대경로> --head <커밋> [--subproject <이름>] [--rerun]`:
   요청 레코드를 쓰거나 이미 있는 요청·결과를 돌려주고 곧바로 끝난다. 어떤 프로필 단계도 시작하지 않는다.
2. **비우기** `dva resource drain --policy <절대경로> --schedule <절대경로>`(`--policy` 는 `DVA_RESOURCE_POLICY`
   로도 받는다): 호스트 실행기(devenv launchd)가 주기적으로 부르는 한 번의 비우기다. 아래 «drain 한 번» 을 따른다.
3. **대기 목록** `dva resource pending [--all]`: 요청 레코드만 읽어 대기·실행 중 요청을 요청 시각 순으로 보여
   준다. 요청마다 마지막 drain 시도 이유(예 `worktree_retained`)를 함께 보인다. `--all` 은 보존 기간 안의 끝난
   요청도 보여 준다. lease·작업 트리·요청 상태를 바꾸지 않는다.
4. **결과 기다리기** `dva resource wait <요청 ID> [--timeout <기간>]`: 요청 레코드만 읽어 그 요청이 끝날 때까지
   기다린다. 아래 «결과 기다리기» 를 따른다. 요청을 합쳐 받은 요청자도 같은 요청 ID 로 같은 결과를 받는다.

네 명령 모두 루트의 전역 `--json` 으로 한 줄 JSON 을 낸다(`dva --json resource request …` 도 같은 꼴이다).

역할 구분(사용자 결정 2026-12-04, «둘 다 유지»): foundation-devbox `docs/dev-loop-speed-direction.md` 의 D3·D7 은
통합 검증 큐와 호스트 실행기를 pipechain 에 둔다(ce-agent-kit TASK-581 의 제출·재개 포트). 이 카드의 대기열은
그와 별개로 **이 호스트의 미룬 테스트**만 다룬다. 통합 판정 튜플(저장소, 후보 SHA, 대상 SHA, 등급)의 제출과
순서·중복 제거는 맡지 않는다. 두 대기열이 같은 heavy 슬롯을 쓰므로 drain 은 같은 host admission 정책으로
입장한다.

### 요청 레코드

- 저장소는 `statedir.HostRoot()` 의 `requests/` 다(`<uid home>/.local/state/sb/dva/requests`). `XDGRoot()` 는
  쓰지 않는다. 요청은 에이전트 세션이 쓰고 drain 은 launchd 가 읽는데, 두 환경의 `HOME`·`XDG_STATE_HOME` 이
  다를 수 있다. CI 영수증과 resource admission 도 같은 이유로 HostRoot 를 쓴다
  (`internal/cirun/cirun_report.go` «sessions must share UID-owned resource locks»).
- 요청 기록은 git 을 `ciretry` 의 `cleanEnv` 처럼 `GIT_*` 를 뺀 환경으로 부른다(훅이 물려준 `GIT_DIR` 이
  `git -C` 를 돌리지 못하게). root 는 `filepath.EvalSymlinks` 로 정규화한 git 작업 트리여야 한다. 그때
  `rev-parse --show-toplevel`(작업 트리 꼭대기, `filepath.EvalSymlinks` 로 푼다), root 의 꼭대기 기준 상대 경로
  (`filepath.Rel`, 결과가 `..` 이거나 `../` 로 시작하면 꼭대기 밖이라 거절),
  `rev-parse --path-format=absolute --git-common-dir`(공통 디렉터리, `filepath.EvalSymlinks` 로 푼다. 링크를 거쳐
  닿은 작업 트리의 요청도 같은 열쇠가 되게), `rev-parse --show-object-format` 를
  레코드에 남긴다. head 는 그 형식의 전체 16진수(sha1 40자, sha256 64자, 대문자는 소문자로 바꿔 열쇠와
  레코드에 쓴다)이고 `cat-file -e <head>^{commit}` 를 통과해야 한다. 이 검증(git 작업 트리가 아님, 꼭대기 밖,
  head 형식·커밋)에 걸리면 레코드 없이 종료 코드 2(이유 `invalid_request`, 상태 `rejected`)다. root 의 상대
  경로가 head 의 디렉터리여야 한다(아래와 같은 `cat-file` 질의의 답이 `tree`, 꼭대기면 묻지 않는다).
  아니면(무시되었거나 커밋하지 않은 디렉터리) drain 이 시작 디렉터리를 찾지 못해 시도마다 heavy 슬롯을
  쓰므로 `ignored_input`(그 경로)이다. 이 검사는 root·head 검증에 들어 설정을 읽기 전이므로, 걸리면 설정
  오류를 보지 않고 끝난다. profile 이 그 head 의 `dva.yml` 에
  있는지는 drain 이 본다. 요청 때 root 에서 찾은 설정 파일을
  `filepath.EvalSymlinks` 로 푼 경로가 꼭대기 밖에 있으면 종료 코드 2(이유 `config_outside_head`)로 거절한다(drain
  과 같은 검사). 설정 파일 자체도 아래 덮어쓰기·모듈 파일과 같이 head 로 가린다. 작업 사본에만 있으면(새로
  만들었거나 무시된 `svc/dva.yml`) drain 의 `DiscoverFile` 이 조상의 다른 `dva.yml` 을 찾아 다른 프로필을 돌릴
  수 있으므로 `ignored_input` 이다. 설정 파일의 꼭대기 기준 글자 경로(`filepath.Rel(꼭대기,
  DiscoverFile(root))`, 파일 이름의 링크는 풀지 않는다. root 와 꼭대기는 이미 링크를 푼 경로다)를 레코드에 남긴다. drain 은 작업 트리 안의 설정만 쓰기 때문이다(«cirun 변경» 의
  설정 읽기). 지금 `findConfig`(`internal/config/load.go`)는 내보내지 않고 `DVA_FILE` 을 먼저 읽으므로,
  `DVA_FILE` 을 보지 않고 위로 찾는 내보낸 함수 `config.DiscoverFile(dir) (string, error)` 를 새로 둔다(찾지
  못하면 오류). 요청과 drain 은 그 경로 f 로 설정을 `config.Load(<시작 디렉터리>, config.ForCI(),
  config.FromFile(f))` 로 읽는다(`FromFile` 이 있으면 `DVA_FILE` 을 보지 않는다, `internal/config/load.go`).
- 요청은 drain 작업 트리에서 달라질 입력을 그때 본다(«작업 트리» 의 작업 트리에 없는 입력). 대상은 설정 파일,
  요청 root 설정이 선언한 모든 `env_file`(필수·선택), 설정의 덮어쓰기 파일, 설정이 읽는 `modules:` 파일이다. 덮어쓰기
  파일 이름은 `config.Load` 처럼 설정 파일 경로에서 끌어낸다(`internal/config/load.go`,
  `strings.TrimSuffix(경로, ".yml") + ".override.yml"`: `dva.yml` 이면 `dva.override.yml`, `dva.yaml` 이면
  `dva.yaml.override.yml`). 모듈 경로는 설정 읽기가 푼 그대로다. `env_file` 은 설정 읽기와 같은 방법으로 푼다.
  `ResolveEnvFilePath(선언, c.EnvFileScope())`(`internal/config/envinput.go`)의 결과가 상대 경로면
  `c.FileDir()` 에 이어 `filepath.Clean` 한다. 이것이 글자 경로 L 이다(심볼릭 링크를 풀지 않는다). 안팎은 L 의
  꼭대기 기준 `filepath.Rel` 로 가린다. 입력의 내용은 쓰지 않는다.
- «있음» 은 설정 읽기의 `InspectEnvFiles` 와 같다(`os.Open` 이 `fs.ErrNotExist` 가 아님,
  `internal/config/envinput.go`). 그래서 끊긴 링크는 요청과 drain 에서 같게 «없음» 이다.
- 꼭대기 안 L 은 작업 사본이 아니라 head 로 본다. `GIT_*` 뺀 환경에서 `git cat-file --batch-check
  --follow-symlinks` 에 `<head>:<L 의 꼭대기 기준 경로>` 를 준다(`git help cat-file`: `-e` 는 경로 중간의 커밋된
  디렉터리 링크를 따르지 않는다). drain 작업 트리에는 head 의 트리만 있으므로 이 답이 drain 이 볼 것이다.
  - 질의는 `--batch-check -Z` 로 하고 입력도 `<head>:<경로>\0` 으로 준다(입력과 답 모두 NUL 구분, 경로에
    줄바꿈이 있어도 풀 수 있게). 요청과 drain 은 `-Z` 가 있는지 저장소 없이 시험한다. `cat-file` 은 옵션을
    읽기 전에 저장소를 찾으므로, 저장소 밖에서 빈 입력으로 시험하면 `-Z` 가 없는 것과 저장소가 없는 것이 같은
    종료 코드 128 이 된다(drain 은 1 단계에서 아직 저장소를 모르고 launchd 는 `/` 에서 시작한다). 그래서
    `GIT_*` 를 뺀 환경에 `LC_ALL=C` 를 더해 `git cat-file -h` 를 부른다(`-h` 하나만 준다. 다른 옵션과 함께
    주면 저장소를 먼저 찾는다). 이 도움말은 저장소를 찾지 않고 종료 코드 129 로 표준 출력에 옵션 목록을 내며,
    그 줄 가운데 하나가 `^\s+-Z\s` 에 맞아야 한다(줄마다 맞춘다). 종료 코드가 129 가 아니거나 맞는 줄이
    없으면(`-Z` 가 없는 판) 설정 오류(`config_error`)다. 요청은 인자를 읽은 바로 뒤, root·head 를 검증하기
    전에 이 시험을 하고(root 검사도 이 질의를 쓰므로), `-Z` 가 없으면 종료 코드 2 로 끝난다. drain 은
    «drain 한 번» 1 의 검사로 시험하고, `-Z` 가 없으면 아무것도 바꾸지 않고 종료 코드 2 로 끝난다.
  - `blob` 이면 head 에 있다. 기록은 (꼭대기 기준 경로, 있음)이다. 작업 사본에서 지운 커밋된 파일도 같다.
  - `tree` 는 파일이 아니다. `commit`(gitlink, 대상이 객체 저장소에 있음)은 아래 `submodule` 과 같다. 둘 다
    head 에 없는 것으로 본다.
  - `symlink`(꼭대기 밖을 가리키거나 절대 경로인 커밋된 링크. 절대 경로 링크는 꼭대기 안을 가리켜도 여기
    든다. 보수적으로 막는 것이다)는 drain 에서도 요청자 쪽 밖 파일을 읽는다. `env_file` 이면
    «다르게 풀릴 입력», 설정·덮어쓰기·모듈 파일이면 종료 코드 2(이유 `config_outside_head`)다.
  - `<oid> submodule`(gitlink)은 head 의 파일이 아니다. head 에 `.gitmodules` 가 있으면 drain 이 이미
    `submodules` 로 건너뛰지만, 분류를 닫기 위해 «head 에 없는 입력» 으로 본다.
  - 그 밖(`missing`·`dangling`·`loop`·`notdir`)은 head 에 없다. 작업 사본에 있으면 «head 에 없는 입력» 이다.
    무시된 파일, 스테이지만 한 파일, 무시된 링크(`.env` → 커밋된 `.env.development`), 경로 중간의 무시된
    디렉터리 링크가 모두 여기에 든다. 작업 사본에도 없으면 기록은 (꼭대기 기준 경로, 없음)이다. `config.Load(ForCI)` 는 선언의
    꼴만 보고 파일은 읽지 않는다(`finalizeCIConfig`). 요청은 작업 사본의 `InspectEnvFiles` 가 아니라 이
    (위치, 있음) 목록으로 본다. 필수 항목이 없음이면 레코드 없이 종료 코드 2(이유 `env_incomplete`)다. 내용의
    올바름은 보지 않는다. drain 이 head 의 파일로 지금처럼 `envIncompleteError` 를 내고 `skipped` 다.
- 꼭대기 밖 L 은 그 절대 경로와 있음을 그대로 기록한다. 다만 선언(`${VAR}` 를 푼 뒤)이 상대 경로면(`../x.env`)
  drain 에서 drain 작업 트리 기준으로 풀리므로 «다르게 풀릴 입력» 이다. 덮어쓰기·모듈 파일이 꼭대기 밖이면
  종료 코드 2 다.
- 선언(`${VAR}` 를 푼 뒤)이 절대 경로인데 L 이 꼭대기 안이면(`${PWD}/.env`, 저장소 안의 글자 그대로의 경로)
  drain 에서도 요청자 쪽 트리를 가리키므로 «다르게 풀릴 입력» 이다.
- 요청은 먼저 `-Z` 시험(`config_error`, 2)과 root·head 검증(`invalid_request`, 2, root 가 head 의
  디렉터리가 아니면 `ignored_input`, 1)을 이 순서로 하고, 처음 걸린 것으로 설정을 읽지 않고 끝난다. 그 뒤 한
  입력이 여러 규칙에 걸리면 이 순서로 하나만 쓴다: 설정 오류(`config_error`, 2: 설정 읽기 실패, `env_file` 을
  풀지 못함), 꼭대기 밖 설정·덮어쓰기·모듈 파일(`config_outside_head`, 2), «head 에 없는 입력»·«다르게 풀릴
  입력»(`ignored_input`, 1), `env_incomplete`(2).
  요청 전체도 이 순서로 처음 걸린 규칙의 종료 코드를 낸다.
- «head 에 없는 입력» 이나 «다르게 풀릴 입력» 이 하나라도 있으면 레코드를 만들지 않고 `skipped`(이유
  `ignored_input`, 그 경로들)를 돌려준다. drain 에서 언제나 건너뛰어지거나 다른 입력으로 돌 요청이므로
  에이전트가 곧바로 알게 한다. 덮어쓰기·모듈 파일의 «head 에 없는 입력» 도 같다(종료 코드 1).
- 나머지 `env_file` 은 선언 순서로 (위치, 있음) 짝을 레코드에 남긴다. `${VAR}` 는 OS 환경을 읽어
  (`internal/config/environment.go`) launchd 환경에서 다른 파일로 풀릴 수 있고, 선택 파일은 없으면 조용히
  빠진다(`EnvInputCompleteWithSkips`). drain 은 작업 트리에서 같은 규칙(꼭대기는 작업 트리, head 는 같은
  head)으로 목록을 만든다. 그 목록이 레코드와 다르거나, 거기서 «다르게 풀릴 입력» 이나 «head 에 없는
  입력»(head 에서 `tree`·gitlink 인데 drain 작업 트리에 디렉터리로 있는 경로 등)이 나오면 `skipped`(이유
  `env_file_drift`)다. 요청 root 가 회수되어도 이 목록으로 판정한다.
- 요청은 작업 사본의 설정을, drain 은 head 의 설정을 읽는다. 두 설정의 `env_file` 선언이 다르면(커밋하지
  않은 설정 변경, head 에만 있는 선언) 목록이 달라 drain 에서 `env_file_drift` 다. 설정 파일·덮어쓰기·모듈
  파일은 drain 에서도 «cirun 변경» 의 `config_outside_head` 검사를 받는다. `.sb/dva/` 의 나머지는 DVA 의 실행
  상태라 입력이 아니다.
- 레코드는 요청 ID(`<UTC yyyymmddThhmmssZ>-<임의 16진수 8자>`)·열쇠·profile·subproject·root·꼭대기·상대
  경로·공통 디렉터리·head·요청 시각·요청자 UID·상태·시도 횟수·결과 이유·결과 영수증 경로·지금 시도의 lease
  claim ID·설정 파일의 꼭대기 기준 경로·`env_file` (위치, 있음) 목록·drain 시도 기록을 담는다. 열쇠는 JSON 배열 `["v2", 공통 디렉터리, 상대 경로, subproject, profile, head,
  설정 파일의 꼭대기 기준 경로, env_file (위치, 있음) 목록]`(공백 없는 UTF-8)의 sha256 16진수다. 목록은 선언 순서의 `[위치, 있음]`
  배열의 배열이다(예 `[["svc/.env",true],["/etc/x.env",false]]`, 꼭대기 안의 위치는 꼭대기 기준 경로). 요청한 작업
  트리의 경로(root·꼭대기)는 넣지 않는다(사용자 결정 2026-12-04). 같은 저장소의 다른 작업 트리 10곳이 같은
  커밋·프로필을 요청해도 실행은 한 번이고, 모두 같은 요청 ID 와 같은 결과를 받는다. drain 은 요청자 작업 트리를
  쓰지 않으므로(공통 디렉터리·head·상대 경로로 자기 작업 트리를 만든다) 결과는 요청자와 무관하다. 다만 꼭대기
  밖 `env_file` 과 `${VAR}` 는 요청 환경에 따라 달라질 수 있으므로 (위치, 있음) 목록을 열쇠에 넣는다. 꼭대기
  안 항목의 위치는 꼭대기 기준 경로라 작업 트리마다 같다. 레코드의 root·꼭대기는 처음 요청자의 값이다(영수증의
  `request` 객체도 그렇다). 합쳐진 요청자는 레코드에 남기지 않는다. 각자 돌려받은 요청 ID 로 결과를 찾는다.
- 모든 쓰기는 `requests/lock` 에 배타 flock 을 잡고 임시 파일 + rename 으로 한다. 잠금은 상태 바꿈 한 번
  동안만 잡고 실행 내내 잡지 않는다. 잠금 대기는 5초까지이고, 넘으면 저장소 오류로 끝난다. 읽기(`pending`·
  `wait`)는 같은 파일에 공유 flock 을 잡고, 대기 한계도 같은 5초다(넘으면 저장소 오류 5). `requests/` 나
  잠금 파일이 없으면 `pending` 은 만들지 않고 빈 목록을 보인다. 파일은 0600, 디렉터리는 0700 이다. 레코드는
  `O_NOFOLLOW` 로 열고 소유자·모드·일반 파일을 확인한다(`resourceadmission` 의 `openPrivateRegular` 와 같은 검사).

### 요청 상태와 중복

- 상태: `pending`, `running`, 끝난 상태 `pass`·`fail`·`unknown`·`skipped`. `running` 은 drain 이 꺼낸 순간부터
  결과가 정해질 때까지다(입장 대기 포함).
- 바뀜: `pending → running`(꺼냄). `pending → skipped`(후보로 볼 때 작업 트리·설정·프로필 판정에서, «drain
  한 번» 4). `running → pending`(시도 횟수 그대로: «결과 대응» 표의 `pending` 줄 모두, 곧 `busy`·첫 단계 전 취소·입장 대기
  한계·재확인 거절·입장 시도 사이 부하·스왑 초과·`QuarantineBlockedError`·저장 오류 되돌림·그 밖의 입장 오류
  되돌림).
  `running → pending`(시도 횟수 +1: `unknown` 이고 횟수가 schedule 의 `max_attempts` 미만).
  `pending → pending`·`pending → unknown`(작업 트리를 만들지 못한 `worktree_add_failed`, 시도 횟수 +1).
  `running → pass·fail·skipped`, 그리고 `running → unknown`(횟수가 상한에 닿음)은 끝난 상태다.
- 열쇠마다 살아 있는(`pending`·`running`) 요청은 하나뿐이다. 같은 열쇠의 요청이 살아 있으면 새로 만들지 않고
  그 요청을 돌려준다. 같은 열쇠의 마지막 요청이 끝났으면 새로 만들지 않고 그 결과를 돌려준다(`pass` 든
  아니든). 같은 head 의 같은 프로필은 같은 결과를 내므로 실패를 자동으로 다시 돌리지 않는다.
- 순서: 요청은 인자를 읽고 `-Z` 를 시험하고, root·head 를 검증하고(root 가 head 의 디렉터리인지 포함),
  설정을 읽고 «요청 기록» 의 입력 검사를 한 뒤 열쇠를 만든다(열쇠가 입력 목록을 담으므로 합쳐질 요청도
  매번 검사한다). 그 다음 위의 중복 규칙과 `--rerun` 상한이 돌려줄 것을 정한다.
  `ignored_input`·설정 오류는 열쇠를 만들기 전에 끝나 레코드를 만들지 않으므로 `--rerun` 몫을 쓰지 않는다. 검사는
  잠금 밖에서 하므로, 만들기는 배타 잠금을 잡은 뒤 rename 바로 앞에서 중복 규칙과 `--rerun` 상한을 다시 본다.
  그 사이 같은 열쇠의 요청이 생겼으면 만들지 않고 그 요청이나 결과를 돌려준다.
- `--rerun` 은 마지막 결과가 `pass` 가 아닐 때 새 요청을 만든다. 열쇠마다 요청은 처음 1건과 `--rerun` 1건,
  모두 2건까지다. 그 뒤의 `--rerun` 은 새 요청 없이 마지막 결과와 이유 `rerun_limit` 을 돌려준다. 그래서 같은
  head 의 결정적 실패를 에이전트가 거듭 요청해도 heavy 슬롯은 열쇠마다 최대 2회(각 `max_attempts` 안)만 쓴다.
  `retention` 이 지나 끝난 레코드가 지워지면 그 열쇠의 상한도 처음부터 센다. 의도한 동작이다.
  `dva ci retry-failed` 는 쓰지 않는다. Go 시험 실패만 다루고, 기록의 root 인 drain 작업 트리가 없어져 닿을 수
  없으며, 결과가 프로필을 만족하지 않는다(`internal/cli/ci_retry.go`).
- 종료 코드: 0 은 요청이 기록·합쳐졌거나 `pass` 를 돌려준 경우, 1 은 `fail`·`unknown`·`skipped` 를 돌려준 경우,
  2 는 인자·root·head 검증 실패(이유 `invalid_request`)와 설정 오류(`DiscoverFile` 실패, 설정 읽기 실패,
  `env_file` 을 풀지 못함, `-Z` 가 없는 git 은 이유 `config_error`, 꼭대기 밖 설정·덮어쓰기·모듈 파일은
  `config_outside_head`, 없는 필수 env 파일은 `env_incomplete`, 모두 상태 `rejected`), 5 는 레코드 저장소
  오류(잠금·입출력)다. 요청 때의 `ignored_input` 은 `skipped` 라 1 이다. 1·2·5 는 타입 종료 오류
  (`requestExit`, drain 의 `drainExit` 와 같은 방식, «drain 한 번» 5)로 낸다. 루트가 명령 전에 끝내는 오류
  (형식이 잘못된 `DVA_DEADLINE`, cobra 인자 오류)와 타입 없는 내부 오류는 지금처럼 1 이고, 이때는 문서를 내지
  않고 루트의 실패 처리(`--json` 이면 실패 봉투)를 따른다. 그 밖의 종료는 drain 처럼 문서를 하나 내고(`--json` 이면 JSON, 실패 봉투 없음) `requestExit` 는 그 뒤에 끝낸다. 문서에는 요청 ID·상태·이유·영수증
  경로·`exit_code` 가 있다. 레코드 없이 끝나면(검증 실패, 설정 오류, `ignored_input`) 요청 ID·영수증 경로 없이
  상태(`skipped` 나 `rejected`)·이유·`exit_code` 와, `ignored_input` 이면 그 경로 목록(`paths`)을 낸다. 같은 입력과 상태에서 출력은 같다.

### 결과 기다리기

- `dva resource wait` 는 요청 레코드를 2초마다 공유 flock 아래에서 읽는다(쓰기 잠금을 잡지 않는다). 레코드가
  끝난 상태(`pass`·`fail`·`skipped`·끝난 `unknown`)가 되면 `dva resource request` 가 끝난 요청에 내는 것과
  같은 문서(요청 ID·상태·이유·영수증 경로·`exit_code`)를 내고 같은 종료 코드(0 은 `pass`, 1 은 그 밖)로
  끝난다. 이미 끝났으면 곧바로 끝난다. 레코드·lease·작업 트리를 바꾸지 않고 어떤 단계도 시작하지 않는다.
- 요청 ID 가 형식에 맞지 않거나 레코드가 없으면(`retention` 으로 지워진 것 포함) 종료 코드 2(이유
  `unknown_request`)다. `--timeout` 이 지나면 그때의 상태(`pending`·`running`)와
  종료 코드 4(이유 `wait_timeout`)로 끝난다. `--timeout` 은 문자열로 받아 명령 안에서
  `time.ParseDuration` 으로 푼다. 양수여야 하고, 없으면 끝없이 기다린다. 풀지 못하거나 양수가 아니면 종료
  코드 2(이유 `invalid_timeout`)다. 레코드 저장소 오류는 5 다. SIGTERM·SIGINT·SIGHUP 이면 아무것도
  바꾸지 않고 종료 코드 4(이유 `signaled`)로 끝난다. 인자 오류(형식이 틀린 요청 ID, 풀지 못하거나 양수가 아닌
  `--timeout`)와 없는 요청은 상태 `rejected` 로 문서를 낸다. `requests/` 나 잠금 파일이 없으면 만들지 않고
  없는 요청으로 본다. 1·2·4·5 는 `requestExit` 와 같은 방식(문서 하나, 실패 봉투 없음)으로 낸다.
- `wait` 는 `deadline.Start` 를 부르지 않는다. 그래서 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 는 기다림을
  끊지 않고(형식이 잘못된 `DVA_DEADLINE` 은 다른 명령처럼 루트가 종료 코드 1 로 끝낸다), 기다림의 상한은
  `--timeout` 하나다. 종료 코드 124 는 내지 않는다.
- 쓰임: 에이전트는 요청한 뒤 기다리지 않는다. 결과로 이어 할 일이 있는 에이전트 런타임은 이 명령을
  백그라운드로 걸어 두고 다른 일을 한다(Claude Code 는 백그라운드 명령이 끝나면 세션을 다시 부른다). 에이전트가
  `pending` 을 되풀이해 부르는 폴링 대신 이 명령 하나가 기다린다. 런타임별 연결은 devenv ADR-0013(TASK-215)이
  정한다.

### schedule 파일

`--schedule` 은 resource policy 와 다른 파일이다. resource policy 는 `DisallowUnknownFields` 이고 모든 `dva ci`
입장이 함께 읽으므로(`internal/resourceadmission/policy.go`) 그 스키마를 넓히지 않는다. schedule 은 JSON 이고
`ReadPolicy` 와 같은 파일 검사(절대 경로, 심링크 아님, 일반 파일, 소유자, 크기)와 `DisallowUnknownFields` 를
쓴다. 필드:

- `version`(1), `timezone`(IANA 이름, 예 `Asia/Seoul`).
- `windows`: `{start, end, mode}` 목록. 시각은 `timezone` 의 벽시계 `HH:MM`, 시작 포함·끝 제외, `end <= start`
  면 다음 날로 넘어간다. 시각은 `time.Date(…, location)` 으로 그날의 시점 t 로 바꾸고, `time.Date` 가 어느
  쪽인지 보장하지 않는 두 경우는 구현이 직접 정한다. Δ = (t 의 오프셋) − (t−24h 의 오프셋)이다(초).
  두 번 있는 시각은 앞의 시점이다. Δ < 0 이고 t−|Δ| 의 벽시계가 같은 날 같은 `HH:MM` 이면 t−|Δ| 를 쓴다.
  없는 시각(벽시계가 건너뛴 구간)은 그 구간이 끝나는 시점이다. t 의 벽시계가 `HH:MM` 과 다르면 t−24h 의
  `Time.ZoneBounds()` 의 끝(그 뒤 처음 오프셋이 바뀌는 시점)을 쓴다. 두 경우 모두 시험으로 고정한다.
  `mode` 는 `open`(조건 없이 꺼냄)·`load`(부하 조건을 만족할 때 꺼냄)·`closed`(꺼내지 않음)다. 창은 겹치지 않고
  하루를 빈틈없이 덮으며 `closed` 가 하나 이상이어야 한다.
- `load`: `max_load1_per_cpu`(1분 load average 를 `runtime.NumCPU()` 로 나눈 값의 상한, `load` 창에서만 본다),
  `max_swap_used_bytes`(스왑 사용량 상한, `open`·`load` 창 모두에서 본다). darwin 은 `sysctl vm.loadavg`·
  `vm.swapusage`, linux 는 `/proc/loadavg`·`/proc/meminfo` 에서 읽는다. 읽지 못하면 조건을 만족하지 않은
  것으로 본다.
- 기간 값(Go duration, 모두 0 보다 큼): `grace`(중단 유예, 모든 요청에 같은 값), `min_wait`(꺼낼 때 남아야 할 최소 입장 대기),
  `try_wait`(입장 시도 한 번의 대기), `retry_interval`(시도 사이 간격), `watchdog_interval`(벽시계 감시 간격,
  30초 이하), `retention`(끝난 레코드 보존 기간). 정수 `max_attempts`(1 이상).
- 검증: `grace` 는 `procgroup.TerminateGrace`(750ms)·단계 `WaitDelay`(1s, `internal/cirun/cirun_steps.go`)·
  lease 해제(1s)의 합 2.75s 이상이어야 한다. drain 은 OCI·`child_ci` 프로필을 꺼내지 않으므로(아래 «입장»)
  그 정리 시간은 더하지 않는다. 작업 트리 제거는 시험이 아니므로 유예에 넣지 않는다. `try_wait` 은 policy 의
  `aging_interval` − 2s 이하여야 한다(아래 «입장», 만료 뒤 대기 항목 정리 1s 의 여유,
  `internal/resourceadmission/admission.go`). DVA 는 창·임계값을 하드코딩하지 않는다. devenv 의 값(02:00–08:00 `open`, 08:00–09:00·
  16:00–02:00 `load`, 09:00–16:00 `closed`, KST)과 임계값은 devenv TASK-215 가 ADR-0013 에 정하고 그 launchd
  설정이 이 파일을 쓴다. 그 launchd 설정의 `ExitTimeOut` 은 `grace` + 작업 트리 제거(30s)보다 길어야
  한다. 짧으면 launchd 의 SIGKILL 이 `drain_lost` 를 남긴다(devenv TASK-215 에 넘긴다).

### drain 한 번

1. 환경에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS`·`DVA_FILE`·`DVA_CI_SUPERVISOR`·`DVA_RESOURCE_SUPERVISED`·
   `DVA_CI_PARENT_RUN`(`config.CIParentRunEnv`, `dva ci` 단계 안에서 돈다는 뜻)이 있거나 policy·schedule 이
   없거나 잘못되거나 policy 의 `max_heavy` 가 1 보다 작거나 git 의 `cat-file -h` 에 `-Z` 가 없으면(«요청
   기록») 아무것도 바꾸지 않고 종료 코드 2 로 끝난다. drain 은
   supervisor 로 자신을 넘기지 않는다(`internal/cli/ci.go` 의 `DVA_CI_SUPERVISOR` 경로). drain 은 경계를 스스로 정하고 꺼낸 실행에 `DVA_DEADLINE`·`DVA_TIME_BUDGET_SECONDS` 를 넘기지
   않는다. `DVA_FILE` 은 설정을 작업 트리 밖에서 읽게 하므로 받지 않는다. 형식이 잘못된 `DVA_DEADLINE` 은
   루트가 명령 전에 종료 코드 1 로 끝낸다(`internal/cli/root.go`). drain 은 `HostRoot()/drain/` 과
   `HostRoot()/drain/worktrees/` 를 0700 으로 만들고, 둘 다 `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고
   소유자·모드가 맞는지 확인한다.
2. `HostRoot()/drain/drain.lock` 에 배타 flock 을 기다리지 않고 잡는다. 못 잡으면 아무것도 바꾸지 않고 상태
   `already_running`, 종료 코드 0 으로 끝난다. launchd 는 한 label 의 실행을 겹치지 않으므로 이것은 수동 호출과의
   경합이다. 잠금은 실행 내내 잡는다.
3. 이전 drain 의 흔적: 남은 `running` 요청은 결과 `drain_lost`(아래 표)로 처리한다. 작업 트리는 요청이
   아니라 경로로 정리한다. `HostRoot()/drain/worktrees/` 바로 아래의 `^[0-9a-f]{16}$` 이름 디렉터리와
   `<h>.claim`·`<h>.claim.tmp` 파일만 본다(그 밖의 이름은 건드리지 않는다). `<h>.claim.tmp`(쓰기와 rename 사이에
   죽어 남은 임시 파일)는 다음 쓰기가 덮으므로 drain 을 막지 않지만, 쌓이지 않도록 여기서 drain.lock 아래에서
   지운다. 판정에는 쓰지 않고 그 짝 경로의 판정은 `<h>.claim` 으로만 한다. 경로마다 짝 파일 `<h>.claim`(아래 «작업
   트리»)을 읽는다. 짝 파일이 없는 경로는 «작업 트리» 의 흔적 정리대로 그냥 지운다. 짝 파일이 있으면 claim
   ID 로 정한다. claim ID 는 비었거나 `^[0-9a-f]{32}$`(`ClaimDigest` 와 같은 꼴)여야 하고, 아니면 경로 조합에
   쓰지 않고 남긴다. 지울 수 있는 경로는 claim ID 가 비었거나(입장 전에 죽음), `resourceadmission` 의 `Liveness` 가
   `Ended` 이거나, claim 이 없는(`errors.Is(err, fs.ErrNotExist)`: `Complete` 가 지웠거나 `sweepUnheldClaims`·
   `dva resource recover` 가 보관함으로 옮김, `internal/resourceadmission/liveness.go`) 경로다. 다만 claim 이
   없을 때는 그 claim 의 복구 영수증(`<claim dir>/<claim ID>.recovery-receipt`, `releaseClaim`,
   `internal/resourceadmission/liveness.go`)을 본다. 운영자가 끝났는지 모르는 실행을 받아들였으면
   (`RecoverUnknown`, `internal/resourceadmission/recovery.go`) 남은 프로세스가 그 트리에 쓸 수 있기 때문이다.
   이 판정은 `resourceadmission` 에 새로 내보내는 함수로 둔다. 그 함수의 약속:
   - 영수증이 없으면(`fs.ErrNotExist`, 예 `Complete` 는 영수증 없이 claim 을 지운다) 지울 수 있다.
   - `O_NOFOLLOW` 로 열고 현재 사용자 소유의 일반 파일이며 모드가 0400 인지 본다(`releaseClaim` 이 쓴 뒤
     0400 으로 바꾸므로 0600 만 받는 `openPrivateRegular`·`readRecoveryFile` 은 쓰지 않는다). 64 KiB 상한
     안에서 읽는다(claim 은 8192, 증거는 16384 바이트까지라 base64 와 봉투를 더해도 넘지 않는다). 묶음을 풀어
     `schema` 가 `dva-resource-recovery/1` 인지 보고, 그 안의 `evidence_base64` 를 JSON 으로 풀되
     `workload_state` 만 읽고 모르는 필드를 허용한다(`DisallowUnknownFields` 로 `UnknownRecoveryEvidence` 에
     풀면 스윕·`recover` 영수증이 모두 오류가 되어 트리가 묶인다).
   - 증거의 `workload_state` 가 `"unknown"` 이면(`UnknownRecoveryEvidence`) 남긴다. 다른 증거(스윕·`recover`
     의 `RecoveryEvidence`, `workload_ended`)면 지울 수 있다.
   - 그 밖의 읽기·풀기 오류는 남기고, 그 오류를 drain 시도 기록의 이유로 남긴다.
   남긴 경로는 운영자가 지운다(`docs/ci-resource-recovery.md` 에 적는다). 지울 수 있는 경로는 «작업
   트리» 의 지우기로 작업 트리를 지우고 짝 파일을 지운다. 짝 파일만 있고 경로가 없어도 같은 지우기로 등록을
   지운다. 그 밖의 경로는 둘 다 남긴다. 곧 `Liveness` 가 `Ended` 가 아닌 claim(`NeedsOperator` 포함,
   `sweepUnheldClaims` 가 quarantine 으로 보는 claim)과 `Liveness` 의 그 밖의 읽기 오류다. `drain_lost` 로
   `pending` 에 되돌린 요청은 이 drain 의 후보다. 보존 기간이 지난 끝난 레코드를 지운다. 짝 파일은 레코드가
   아니므로 레코드를 지워도 남는다.
4. 되풀이: 지금이 `closed` 창이면 `closed` 로 멈춘다. 스왑이나(`load` 창이면) 부하가 상한을 넘으면
   `load_high` 로 멈춘다. `pending` 요청을 요청 시각 순으로 하나씩 후보로 본다. 후보마다 이 순서다.
   0. 그 요청의 작업 트리 경로가 남아 있으면(3 이 남긴 경로나 이 drain 이 지우지 못하고 남긴 경로)
      `pending` 그대로 두고 drain 시도 기록에 이유 `worktree_retained` 를 남기고 다음 후보로 간다.
   1. 작업 트리를 만든다(아래 «작업 트리»). 공통 디렉터리나 head 에 닿을 수 없거나 만든 트리가
      sparse-checkout 이면 `skipped` 다. 그 밖에 git
      이 만들지 못하면 일시 오류일 수 있으므로 `unknown`(이유 `worktree_add_failed`, 시도 횟수에 넣음)이다.
      이 `unknown` 은 `running` 을 거치지 않고 «결과 대응» 의 `unknown` 규칙(시도 횟수 +1, 상한이면 끝남)을
      따르고, 4.4 의 `unknown` 처럼 이 drain 에서 다시 후보로 보지 않는다. 짝 파일을 쓰지 못하면
      `store_error`(5)다. 실패한 `add` 가 남긴 경로와 짝 파일은 다음 후보로 가기 전에 «작업 트리» 의
      지우기로 지운다(claim ID 가 비어 지울 수 있다).
   2. 설정을 읽어 프로필·실행 제한을 정한다(아래 «cirun 변경» 의 설정 읽기). 실패나 꺼내지 않는 프로필,
      작업 트리에 없는 입력(아래 «작업 트리»)은 `skipped` 다. `skipped` 면 다음 후보로 가기 전에 작업 트리와 짝
      파일을 지운다. 실행 제한은 요청과 head 마다 레코드에 남긴다.
      다음 drain 은 남은 값으로 4.3 의 조건을 먼저 보고, 맞지 않으면 작업 트리를 만들지 않고 넘긴다. 이것은
      거르기일 뿐이다. 맞으면 4.1→4.2→4.3 을 다시 한다(`ci-budgets.yml` 이 바뀌었을 수 있다). 이 거르기는
      4.0 뒤, 4.1 앞에 한다. 그래서 둘 다 걸리면 4.0 의 `worktree_retained` 만 남는다. 거르기로 넘긴 후보도
      4.3 에서 맞지 않은 것과 같은 이유로 drain 시도 기록을 남긴다(같은 이유가 이어지면 늘리지 않는 규칙도 같다).
   3. 지금 시각으로 «창 경계» 의 꺼냄 조건을 본다. 작업 트리와 설정 읽기에 든 시간은 실행 예산에 넣지
      않는다(조건을 이 뒤의 시각으로 보므로). 맞지 않으면 작업 트리를 지우고 `pending` 으로 두고 다음
      후보로 간다. 이유는 drain 시도 기록에 남는다. 같은 이유가 이어지면 기록을 늘리지 않고 마지막 줄의
      횟수와 시각만 바꾼다. 시도 기록은 요청마다 최근 20 줄까지다.
   4. 맞으면 꺼내(`running`) 입장·실행하고 결과를 기록한 뒤 4 의 처음으로 간다. 이 drain 의 4.4 실행이 `unknown`
      으로 `pending` 에 되돌린 요청은 이 drain 에서 다시 후보로 보지 않는다(3 의 `drain_lost` 는 후보다). 다음 시도는 다음 drain 이다.

   맞는 후보가 없으면 `idle`(대기 없음)이나 `deferred`(대기는 있으나 맞는 것 없음)로 멈춘다. 3 에서 경로를 남겼거나
   이 drain 이 작업 트리를 지우지 못하고 남겼거나(quarantine 으로 일부러 남긴 트리는 들지 않는다) 4.0 에서
   건너뛴 후보가 있었고 멈춘 상태의 종료 코드가 0 이면(`closed`·`load_high`·`contended`·`idle`·`deferred`·
   `self_quarantined`) 상태는 `worktree_retained` 이고 멈춘 원래 상태는 멈춤 문서의 `stop_reason` 에 남는다
   (운영자가 남은 트리를 봐야 한다). 종료 코드가 0 이 아닌 상태는 그대로다. 멈춤 문서는 남긴 경로마다
   (경로, 이유)를 `retained` 에 싣는다. 살아 있는 레코드가 없는 경로(예 `drain_lost` 가 `max_attempts` 에 닿음)의
   영수증 읽기 오류도 여기서 보인다. 입장 대기
   한계·재확인 거절·입장 시도 사이 부하 초과·`busy` 로 요청을 되돌리면 같은 요청을 곧바로 다시 꺼내지
   않고 멈춘다. 부하 초과면 `load_high`, 나머지는 `contended` 다. 첫 단계 전 감시 취소(«창 경계»)도
   `contended` 다. 다른 프로세스의 quarantine 으로 막히면 `quarantine_blocked` 로 멈춘다. 이 drain 이 방금
   자기 실행을 quarantine 했으면 다음 후보를 보지 않고 `self_quarantined` 로 멈춘다. drain 프로세스가 아직
   살아 있어 다음 heavy 입장이 그 claim 에 막히기 때문이다(`internal/resourceadmission/liveness.go`). drain 이
   끝나면 다음 drain 의 3 이 그 claim 을 다시 판정한다.
5. 출력은 멈춘 상태와 처리 건수다. 종료 코드: 0 은 `closed`·`load_high`·`idle`·`deferred`·`contended`·
   `already_running`·`self_quarantined`, 3 은 `quarantine_blocked`·`worktree_retained`(운영자 복구가 필요하다,
   `docs/ci-resource-recovery.md`), 4 는 `signaled`(6), 2 는 `config_error`(1, «입장» 의 그 밖의 입장 오류), 5 는
   `store_error`(레코드·짝 파일 저장 오류)다. 요청의 실행 결과는 종료
   코드에 넣지 않는다. 0·1 밖의 코드는 새 타입 종료 오류(`drainExit`)로 낸다. 루트의 종료 처리
   (`internal/cli/root.go`)는 지금 `resourceChildExit`(`internal/cli/resource.go`)를 `--json` 실패 출력
   (`emitFailureJSONFor`, `"exit_code": 1` 고정) 전에 `os.Exit` 한다. drain 은 0·2·3·4·5 종료에서 멈춤 문서(상태·처리
   건수·`exit_code`)를 표준 출력에 하나 낸다. 그래서 실패 봉투는 나오지 않는다(`output.StdoutHasDocument`).
   `drainExit` 는 그 문서를 낸 뒤 그 코드로 끝난다. 문서를 내기 전의 저장소 오류도 5 다. 1 은 루트가 명령 전에
   끝내는 오류(형식이 잘못된 `DVA_DEADLINE`, cobra 인자 오류)와 타입 없는 내부 오류뿐이다. 1 일 때는 멈춤
   문서를 내지 않고 루트의 실패 처리(`--json` 이면 실패 봉투)를 따른다. 전역 `--dry-run` 은 잠금만 잡고, 작업 트리를 만들지 않고,
   창·부하 판정과 후보 목록을 보인다. 레코드에 남은 실행 제한(4.2)이 있는 후보는 그 값으로 꺼냄 조건을 보이고,
   없는 후보는 작업 트리 없이 알 수 없으므로 `limit_unknown` 으로 보인다. 3 의 흔적 판정은 읽기만 한다. 실제 실행이 지울 경로는 지운 것으로
   보고, 실제 실행이 남길 경로만 `retained` 에 싣고, 그 때문에 바뀔 멈춤 상태를 `stop_reason` 과 함께 보인다(실제
   실행과 같은 결과를 보이도록). 상태·lease·작업 트리를 바꾸지 않는다.
6. drain 이 SIGTERM·SIGINT·SIGHUP 을 받으면(`dva ci` 와 같은 집합, `internal/cli/ci.go`) 실행 중 요청을 취소하고(첫 단계 전이면 `pending` 으로 되돌리고, 뒤면
   `unknown`), «cirun 변경» 의 정리 판정대로 lease 를 끝내거나 quarantine 하고, quarantine 이 아니면 작업
   트리를 지우고, 잠금을 놓고 `signaled` 로 끝난다.

### 입장

drain 이 lease 를 직접 잡는다(`resourceadmission.Acquire`). `cirun` 의 입장 receipt(`admission_observe.go`)를
쓰지 않으므로 drain 의 대기 만료가 MON-007 이 세는 `timed_out` 입장 기록과 섞이지 않는다.

- 꺼내지 않는 프로필: OCI 단계나 `child_ci` 단계가 있는 프로필은 `skipped`(이유 `unsupported_admission`)다.
  지금 DVA 도 이 프로필에 admission 선언을 거절한다(`internal/config/ci.go` 의 `validateCIProfile`). 컨테이너는
  docker 데몬 안에 살고(`internal/cirun/ociexec/docker.go`), `child_ci` 자식의 단계는 새 프로세스 그룹에서
  돌아(`procgroup.Start`) lease 에 프로세스 증거가 남지 않는다. 그래서 drain 이 죽으면 claim 이 자동으로
  풀리는데 실행은 남는다. 이 프로필을 대기열에 넣으려면 먼저 lease 에 그 증거를 남기는 일이 따로 필요하다.
  이 제외가 닫지 못하는 틈이 있다. 보통 단계가 admission·`host_slot` 없는 `dva ci` 를 부르면 그 자식의
  단계도 새 프로세스 그룹이라 lease 에 남지 않는다. 지금의 프로필 입장도 같은 한계다.
- class 는 프로필 `admission.class` 가 있으면 그것, 없으면(`host_slot` 단계만 있는 프로필 포함) `heavy` 다.
  `host_slot` 단계가 있으면 class 는 `heavy` 여야 하고 policy 의 `max_heavy` 가 1 이어야 한다
  (`internal/cirun/host_slot_bridge.go` 와 같은 조건). 아니면 `skipped`(이유 `host_slot_policy`)다. 우선순위는
  프로필 선언과 상관없이 `background` 다. `dva.yml` 의 `wait_timeout` 은 쓰지 않는다.
- aging: 입장 시도 한 번은 `try_wait` 기한의 `Acquire` 다. 만료되면 대기 항목이 지워지고 `retry_interval`
  (벽시계) 뒤 새 항목으로 다시 시도한다. 그래서 drain 의 대기 항목은 `QueuedAt` 이 `try_wait` 보다 오래되지
  않고 `aging_interval` 에 닿지 않는다. 대기 항목 스키마를 바꾸지 않으므로 같은 호스트의 옛 dva 바이너리도
  같은 순위를 계산한다(`internal/resourceadmission/admission.go` 의 `score`·aged heavy 예약). 시도마다
  스왑과 `load` 창의 부하를 먼저 보고, 넘으면 요청을 되돌리고 `load_high` 로 멈춘다. 대기 한계(아래 «창
  경계»)까지 lease 를 못 받으면 요청을 되돌린다.
- lease 를 받으면 곧바로 짝 파일에 claim ID 를 채우고(«작업 트리» 의 짝 파일), 그 다음 레코드에 쓴다
  (`requests/lock` 아래, `cirun.Run` 앞). 짝 파일이 먼저인 것은 작업 트리를 지킬 근거가 짝 파일이기 때문이다.
  둘 중 하나라도 쓰지 못하면 lease 를 끝내고(`Complete`) 작업 트리를 지우고 요청을 `pending` 으로 되돌리고
  `store_error`(5)로 끝난다. 요청을 되돌리는 쓰기도 실패하면 다음 drain 의 3 이 `drain_lost` 로 처리한다. 그 뒤
  «창 경계» 의 재확인을 하고, 거절되면 lease 를 끝내고(`Complete`) 요청을 되돌린다.
- `QuarantineBlockedError` 는 운영자가 복구할 때까지 되풀이되는 호스트 상태다. 요청을 시도 횟수 그대로
  되돌리고 drain 을 멈춘다. 대기열 상한(`dev/codex/mst/feat/bounded-resource-queue` 가 들어가면 그 `ErrQueueFull`)
  과 «policy 가 기존 상태와 다름» 오류(다른 실행이 옛 policy 로 lease 를 잡고 있음)는 경합으로 보고 다음
  시도까지 기다린다. 이 오류는 지금 문자열뿐이므로(`internal/resourceadmission/admission.go`) 이름 붙은 오류
  `ErrPolicyMismatch` 를 더해 `errors.Is` 로 가린다. 그 밖의 입장 오류(policy 읽기 등)는 요청을 되돌리고 종료 코드 2 로 끝난다.

### cirun 변경

- `cirun.Options`(`internal/cirun/cirun_report.go`)에 drain 만 쓰는 두 필드를 더한다. CLI 로 열지 않는다.
  `HeldLease` 는 drain 이 잡은 `*resourceadmission.Lease` 와 그 class, 그리고 입장에 쓴 policy 다(`Lease` 는
  디렉터리·ID·잠금만 들고 있고 `worker_limits` 는 policy 에 있다). `Request` 는 영수증에 남길 요청
  정보다.
- `HeldLease` 가 있으면 `cirun.Run` 은 프로필 입장을 하지 않고, 프로필 입장 경로가 lease 에 하는 일을 그
  lease 에 한다(`internal/cirun/cirun.go`). 곧 문맥에 `resourceCleanupTracker{lease}` 를 넣어 단계 프로세스
  그룹이 lease 에 증거로 남게 하고(`internal/cirun/resource_cleanup.go`), policy 의 `worker_limits[class]` 와
  `DVA_RESOURCE_WORKER_LIMIT` 를 같은 방식으로 적용하고(`Options.WorkerEnvironment` 는 drain 도 `dva ci` 처럼
  `CARGO_BUILD_JOBS`·`RUST_TEST_THREADS` 가 소유 환경에 있는지로 채운다, `internal/cli/ci.go`), 단계 환경에 `DVA_RESOURCE_SUPERVISED=1` 을 넣는다.
  lease 를 끝내거나 quarantine 하지는 않는다. 대신 정리 확인 여부(`isUncertain`)를 `cirun.Run` 이 돌려주는
  `Report` 의 새 필드 `CleanupUncertain` 으로 돌려준다. drain 은 그
  값이 참이면 `Quarantine()`, 거짓이면 `Complete()` 를 부르고, quarantine 이면 작업 트리를 지우지 않는다.
  영수증의 `admission` 에는 결과 `held` 와 claim ID 를 남긴다(정리 미확인이면 `quarantined`).
- `host_slot` 단계: `HeldLease` 의 heavy lease 가 그 슬롯이다. `resolveHostSlotBridge` 와 TASK-621 파일 슬롯
  (`acquireHostSlot`, `internal/cirun/cirun_steps.go`)을 둘 다 건너뛴다. 꺼낼 때 class·`max_heavy` 를 이미
  확인했다(«입장»).
- 단계 안에서 부른 `dva ci`·`dva resource run` 이 admission 이나 `host_slot` 을 쓰면 지금의 바깥 lease 아래와
  같이 «nested resource admission is unsupported»·«nested host_slot resource admission is unsupported»
  (`internal/cirun/cirun.go`·`host_slot_bridge.go`, `dva resource run` 은 `internal/cli/resource.go:59`)로
  거절되어 `fail` 이 된다. 단계 단위 입장과 양보
  (`dev/claude/mbp/fix/step-granular-admission`)가 들어가도 `HeldLease` 실행은 양보·재입장하지 않는다.
- 영수증 `Report` 에 `request` 객체(요청 ID, 요청 root, head, 시도 번호)를 더한다. `MarshalJSON` 과
  `UnmarshalJSON` 의 wire 구조체(`internal/cirun/cirun_report.go`)에 `omitempty` 로 넣는다. 옛 바이너리는
  `json.Unmarshal` 이 모르는 필드를 무시하므로 읽을 수 있다. `cirun.Run` 이 영수증을 쓰기 전에 오류로
  돌아오면(옵션·설정 검증 등) 영수증이 없다. 그때 레코드의 영수증 경로는 비고 이유에 오류가 남는다.
- `Report.Root` 는 지금처럼 실행 root(drain 작업 트리 안의 경로)다. 잠금·`receiptActive`·`parentRun`·reuse
  cache·fingerprint·`RepositoryLocalID` 의 뜻은 그대로다. 요청자는 결과를 요청 레코드의 영수증 경로로 찾는다
  (`dva resource request` 와 `pending --all` 이 보여 준다). `dva ci history` 의 root 별 이력
  (`history_analysis.go`·`history_summary.go`)에는 요청 root 로 drain 실행이 나오지 않는다. 이것은 이 카드의
  범위 밖이다.
- 설정 읽기: drain 은 `dva ci` 와 같은 순서로 읽는다(`internal/cli/ci.go`: `loadConfig(config.ForCI())`,
  `ciSubprojectDeclared(c, "", subproject)` 로 요청의 subproject 확인, `ResolveCIProfile`,
  `newOwnedConfigEnvironment`, `envIncompleteError`). subproject 는 `Options.Subproject` 로 넘긴다. `request` 에는
  `--project` 가 없으므로 자식 설정을 읽는 `ciOwner` 는 쓰지 않는다. 시작 디렉터리는 `<작업 트리>/<상대 경로>` 이다. `loadConfig` 는 처음 읽은 설정을
  패키지 전역 `cfg` 에 두고 다음 호출에 그대로 돌려주므로(`internal/cli/root.go`), drain 은 전역을 쓰지 않고
  후보마다 «요청 기록» 의 `config.Load(…, config.FromFile(config.DiscoverFile(…)))` 를 새로 부르는 함수를 쓴다. drain 프로세스의 현재
  디렉터리는 바꾸지 않는다. `DiscoverFile` 은 위로 `/` 까지 올라간다. drain 은 `DVA_FILE` 도 받지 않고(«drain
  한 번» 1), `EvalSymlinks(c.FilePath())` 나 덮어쓰기·`modules:` 파일을 푼 경로가
  `EvalSymlinks(<작업 트리>)` 안이 아니면 `skipped`(이유 `config_outside_head`)다. `DiscoverFile` 이 돌려준
  경로가 `filepath.Join(EvalSymlinks(<작업 트리>), <레코드의 설정 파일 경로>)` 와 다르면 `skipped`(이유
  `config_drift`)다. 두 쪽 모두 앞부분만 링크를 푼 경로이고 파일 이름은 글자 그대로다(`findConfig` 는
  `filepath.Abs` 만, `ConfigFileInDir` 는 `filepath.Join` 만 한다, `internal/config/load.go`·`config.go`). 그래서
  `HostRoot()` 가 링크 아래여도, 커밋된 `svc/dva.yml` 이 트리 안 다른 파일을 가리키는 링크여도 같다. drain 은
  `EvalSymlinks(<작업 트리>)` 를 꼭대기로도, 시작 디렉터리의 앞부분으로도 쓴다(`HomeDir` 가 링크 아래여도
  `filepath.Rel` 이 꼭대기 안 경로를 밖으로 보지 않게). 디렉터리가 아니라 파일을
  푸는 것은 head 에 커밋된 `dva.yml` 이 밖을 가리키는 심볼릭 링크일 수 있어서다. 작업 트리
  조상의 `dva.yml` 이 실행 root·프로필이 되지 않게 하기 위해서다. 사용자 수준 설정과 `ci-budgets.yml`
  (`internal/config/ci_budget.go`)은 drain 프로세스의 환경에서 읽는다. 요청자의 환경은 복사하지 않는다(비밀이
  섞일 수 있다). 그래서 devenv 의 launchd 설정은 `HOME`·`PATH`·`XDG_CONFIG_HOME` 을 사용자 로그인 세션과 같게
  준다(devenv TASK-215). drain 은 그 세 값을 drain 시도 기록에 남긴다.

### 작업 트리

- 경로는 `HostRoot()/drain/worktrees/<sha256(공통 디렉터리) 앞 16자>` 다. 요청 root 로 정하지 않는다. 열쇠가
  root 를 담지 않아 합쳐진 요청의 root 는 처음 요청자의 것일 뿐이기 때문이다. 같은 저장소의 요청은 같은 경로를
  쓰고 실행 root 는 그 아래 상대 경로이므로, 실행 root 별 reuse cache(`internal/cirun/ci_reuse.go` 의
  `sha256(root)` 디렉터리)가 저장소·상대 경로마다 하나로 남고 어느 작업 트리가 요청했든 다시 맞는다. 그
  대신 남긴 경로 하나(«drain 한 번» 3)는 그 저장소의 모든 요청(작업 트리·상대 경로·프로필과 상관없이)을 4.0
  에서 `worktree_retained` 로 묶는다. 남긴 경로는 운영자가 지울 때까지 그 저장소의 실행을 막는다.
  다만 `outputs` 를 선언한 단계는 출력 상태를 확인하므로(`loadReuse`) 작업 트리를 지운 뒤에는 다시 맞지 않는다.
  drain 은 한 번에 하나라 경로가 겹쳐 쓰이지 않는다.
- 만들기: 먼저 짝 파일(아래)을 claim ID 없이 쓴다. 그 뒤 `git -c core.hooksPath=/dev/null --git-dir=<공통
  디렉터리> worktree add --force --force --detach <경로> <head>`(요청 때 남긴 공통 디렉터리, `GIT_*` 뺀 환경,
  요청자 저장소의 `post-checkout` 훅을 돌리지 않음). 이 경로는 drain 만 쓰므로 `--force` 두 번으로 죽은 drain 이
  남긴 같은 경로의 등록(없어졌거나 잠긴 것)을 덮는다(`git help worktree` 의 `--force`). 그래서 남은 등록이
  다음 요청을 `skipped` 로 만들지 않는다. 요청자의 작업 트리가
  이미 회수되어도 공통 디렉터리가 있으면 만든다. 공통 디렉터리나 head 에 닿을 수 없으면 `skipped`, 그 밖의
  실패는 `unknown`(이유 `worktree_add_failed`)이다(«drain 한 번» 4.1).
- 새 작업 트리는 공통 디렉터리의 설정을 읽고, `worktree add` 가 주 작업 트리의 `info/sparse-checkout`·
  `config.worktree` 를 옮겨 올 수 있다. 그래서 만든 뒤 작업 트리에서 `config --type=bool core.sparseCheckout` 이
  참이면 head 의 파일이 빠진 트리라 단계가 `fail` 로 고정될 수 있으므로 작업 트리를
  지우고 `skipped`(이유 `sparse_checkout`)다. partial clone 의 빠진 객체나 LFS 내용은 checkout 이 내려받는다.
  launchd 환경에서 내려받지 못해 `add` 가 실패하면 위의 `worktree_add_failed` 이고 `max_attempts` 안에서만
  다시 본다. LFS 포인터 파일이 내용 대신 남아 단계가 잘못 실패하지 않도록 `add` 에 `-c filter.lfs.required=true`
  (smudge 를 하지 못하면 checkout 이 실패한다)와 `-c filter.lfs.smudge="git-lfs smudge -- %f"`·`-c
  filter.lfs.process="git-lfs filter-process"`(설정의 `--skip-smudge` 를 덮는다)를 준다. `GIT_LFS_SKIP_SMUDGE` 는
  `GIT_*` 를 뺀 환경이라 들어오지 않는다. LFS 를 쓰지 않는 저장소에는 영향이 없다.
- 작업 트리에 없는 입력: 새 작업 트리에는 git 이 무시하는 파일과 서브모듈 내용이 없다. 그런 입력이 필요한
  요청은 단계가 실패해 `fail` 로 고정되지 않도록 꺼내기 전에 `skipped` 로 가린다. head 에 `.gitmodules` 가
  있으면 이유 `submodules`, `env_file` (위치, 있음) 목록이 레코드와 다르면 이유 `env_file_drift` 다(«요청 기록»).
  head 에 없는 꼭대기 안 입력은 요청이 이미 `ignored_input` 으로 돌려보냈다. 필수 env 파일이
  어디에도 없으면 지금처럼 `envIncompleteError` 로 `skipped` 다. 단계가 읽는 그 밖의 무시된 파일은 가리지
  못한다. 그런 단계의 실패는 `fail` 이고, 요청자는 `--rerun` 이 아니라 무시된 입력을 없애는 것으로 고친다.
  `.gitmodules` 가 있는 head 를 모두 건너뛰는 것은 의도다. 서브모듈을 쓰는 단계를 가리지 못하기 때문이다.
- 짝 파일: `worktree add` 앞에 `HostRoot()/drain/worktrees/<h>.claim`(claim ID, 공통 디렉터리, 요청 ID, 0600)을
  claim ID 없이 쓰고, lease 를 받으면 `cirun.Run` 앞에 claim ID 를 채워 rename 으로 바꾼다. 임시 파일
  `<h>.claim.tmp` 는 `O_CREAT|O_TRUNC|O_NOFOLLOW`(`O_EXCL` 아님)로 연다. 쓰기와 rename 사이에 죽어 남은 임시 파일이
  다음 쓰기를 막지 않게 한다. rename 이 일어나지 않았으므로 `<h>.claim`(이나 그 없음)이 정본이다. 쓰지 못하면 짝
  파일이 없는 작업 트리를 만들지 않는다. lease 를 받은 뒤 채우지 못하면 lease 를 끝내고(`Complete`) 작업
  트리를 지우고 요청을 `pending` 으로 되돌리고 종료 코드 5 로 끝난다. 정리를 확인하고 작업 트리를 지운 뒤에만
  짝 파일을 지운다. 레코드는 지금
  시도만 담고 보존 기간에 지워지므로, 남긴 작업 트리를 지킬 근거는 레코드가 아니라 이 파일이다.
- 지우기: 실행이 끝나 `cirun.Run` 이 돌아오고 lease 를 놓은 뒤 `git --git-dir=<공통 디렉터리> worktree remove
  --force --force <경로>` 로 지운다(잠긴 등록도 지운다). 경로가 이미 없으면 git 이 거절할 수 있으므로 그때는
  등록을 남기고 다음 만들기의 `--force --force` 가 덮게 한다. 공통 디렉터리가 사라졌거나, 경로가 있는데 git 이
  지우지 못하면(`git worktree add` 중에 죽어 `<경로>/.git` 이 없거나 잘린 반쯤 만든 트리는 `remove` 의 검사에
  걸린다) 지울 수 있는 경로만 직접 지운다. 지울 수 있는 경로는 «drain 한 번» 3 과 같다(claim ID 가 비었거나,
  `Liveness` 가 `Ended` 이거나, claim 이 없음). 이 drain 이 방금 `Complete` 로 놓은 lease 의 claim 도 없는
  claim 이다. `Lstat` 으로 심볼릭 링크가 아닌 디렉터리이고 `HostRoot()/drain/worktrees/` 바로 아래인지 확인한
  뒤, 그 아래 디렉터리에 소유자 쓰기 권한을 더하고(심볼릭 링크는 따르지 않는다, 읽기 전용 Go 모듈 캐시 같은
  0555 디렉터리) `os.RemoveAll` 로 지운다. 등록은 다음 만들기의 `--force --force` 가 덮게 둔다. 지웠으면 그 뒤
  짝 파일을 지운다. 그래도 지우지 못하면 경로와 짝 파일을 모두 남긴다. 그 저장소(공통 디렉터리)의 요청은 4.0 에서
  `worktree_retained` 로 보인다. `add` 는 비지 않은 경로를 어느 옵션으로도 덮지
  않으므로 이 지우기가 없으면 그 저장소의 요청이 4.0 에 영영 걸린다. 전역 `git worktree prune` 은 부르지
  않는다.
- 이전 drain 의 흔적 정리는 `HostRoot()/drain/worktrees/` 아래 경로만 다룬다. 남길지는 짝 파일의 claim ID
  로 정한다(«drain 한 번» 3). quarantine 이거나 운영자가 필요하면(죽은 drain 의 프로세스 그룹이 남았을 수 있다,
  `sweepUnheldClaims`) 지우지 않고 남긴다. 그 경로를 쓰는 저장소의 요청은 꺼내지 않고 건너뛴다(«drain 한 번»
  4.0, `pending` 그대로). quarantine 이 복구된 뒤의 drain 이 지운다. 짝 파일을 `worktree add` 앞에 쓰므로
  짝 파일이 없는 경로는 git 에 등록되지 않았고 띄운 프로세스도 없다. 그 경로는 git 없이 지우기의 직접 지우기
  (`Lstat` 확인 포함)로 지운다.

### 창 경계

- 경계 B 는 지금 뒤에 처음 시작하는 `closed` 창의 시작이다. 벽시계 감시는 B 에서만 끊는다. `open`·`load` 창의
  끝(예 08:00·02:00)에서는 끊지 않는다. 이것은 devenv TASK-215 의 «금지 창 시작에 실행 중이면 멈춘다» 와 같다.
- 유효 한계 = 입장 대기 한계 + 프로필 실행 제한 + 유예(schedule 의 `grace`). 실행 제한은 해석된 프로필
  `Timeout` 이다. `dva.yml` 의 `timeout` 이 없으면 `ci-budgets.yml` 에서 채운다(`internal/config/ci_budget.go`
  의 `resolveCIBudget`). 프로필 검증이 양수만 받는다(`internal/config/ci.go` 의 `validateCIProfile`·
  `parsePositiveCIDuration`). 대기 한계 = B − 지금 − 실행 제한 − 유예.
- 꺼냄 조건: «지금 + 실행 제한 + 유예 + `min_wait` ≤ B» 와, `load` 창이면 부하 조건. 실행 제한 + 유예 +
  `min_wait` 이 schedule 에서 가장 긴 연속 비-`closed` 구간보다 길면 영원히 맞지 않으므로
  `skipped`(이유 `exceeds_window`)다.
- lease 를 받은 직후 재확인: «지금 + 실행 제한 + 유예 ≤ B», 스왑, `load` 창이면 부하.
- 벽시계 감시: `watchdog_interval` 마다 벽시계를 읽어 B 를 넘었으면 실행을 취소한다. Go 의 타이머는 단조
  시계라 macOS 잠자기 동안 멈출 수 있어 타이머만 믿지 않는다. `DVA_DEADLINE` 으로 끊지 않는다(그 결과는
  `timed_out` 이다, `docs/ci-budget.md`). B 에서 끊긴 실행은 금지 창에 걸친 실행(위반)으로 센다(devenv MON-007
  종료 조건 (a)). full 은 8–17분 걸린다(`decisions/621-host-slot-serialization.md`).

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
| 벽시계 감시가 B 에서 끊음 | `unknown`(이유 `window_boundary`) | 넣음 |
| 이전 drain 이 남긴 `running`(이유 `drain_lost`) | `unknown` | 넣음 |
| 영수증 `skipped`(SkipReason `no-applicable-steps`, `internal/cirun/cirun.go`) | `skipped`(이유는 그 SkipReason) | 넣지 않음 |
| `busy`(이름 붙은 `locks:` 를 다른 실행이 잡음) | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 첫 단계 전 취소, 입장 대기 한계, 재확인 거절 | `pending` 으로 되돌리고 drain 멈춤(`contended`) | 넣지 않음 |
| 입장 시도 사이 부하·스왑 초과 | `pending` 으로 되돌리고 drain 멈춤(`load_high`) | 넣지 않음 |
| `worktree add` 가 공통 디렉터리·head 도달 밖의 이유로 실패(이유 `worktree_add_failed`) | `unknown` | 넣음 |
| 만든 작업 트리가 sparse-checkout(이유 `sparse_checkout`, 작업 트리는 지운다) | `skipped` | 넣지 않음 |
| `QuarantineBlockedError` | `pending` 으로 되돌리고 drain 멈춤(`quarantine_blocked`) | 넣지 않음 |
| lease 를 받은 뒤 짝 파일·레코드 쓰기 실패 | `pending` 으로 되돌리고 drain 멈춤(`store_error`) | 넣지 않음 |
| «입장» 의 그 밖의 입장 오류(policy 읽기 등) | `pending` 으로 되돌리고 drain 멈춤(`config_error`) | 넣지 않음 |
| 공통 디렉터리·head 에 닿을 수 없음, head 의 프로필 없음·잘못됨, 설정·환경 불완전, `config_outside_head`, `config_drift`, `submodules`, `env_file_drift`, `exceeds_window`, `unsupported_admission`, `host_slot_policy` | `skipped`(이유) | 넣지 않음 |
| 이 drain 의 `Quarantine()` | 그 요청은 결과대로, drain 멈춤(`self_quarantined`) | — |

`launch_failed` 를 가리려면 단계 보고(`StepReport`, `internal/cirun/cirun_report.go`)에 프로세스를 띄우기 전
실패를 표시하는 필드(`launch_failed`, `omitempty`)를 더한다. `BeginLaunch`·`startProcess` 의 오류 경로
(`internal/cirun/resource_cleanup.go`)가 그 표시를 남긴다.

`unknown` 은 시도 횟수가 `max_attempts` 미만이면 같은 요청 ID 로 `pending` 에 돌아가고, 닿으면 끝난 상태
`unknown` 이다. 결과는 영수증 경로·이유와 함께 레코드에 남고, 영수증의 `request` 와 레코드가 서로를 가리킨다.

### 그 밖

- 요청 기록·대기 목록·결과 기다리기는 테스트를 시작하지 않으므로 devenv 가드가 고정 꼴로 허용할 수 있어야 한다.
  `dva resource drain` 은 쌓인 테스트를 띄우므로 devenv 가드가 옵션과 상관없이 거절한다(devenv TASK-220 은
  cobra 가 하위 명령을 찾는 방식으로 읽는다). 에이전트는 drain 을 부르지 않는다.
- MON-007 최초 기록에서 background `full` 94건 중 26건이 5분 `wait_timeout` 뒤 timed_out 이었다. drain 이 대기
  한계를 창에서 정하고 짧은 시도를 되풀이하는 이유다.
- 요청 뒤 원래 브랜치가 움직여도 drain 은 기록된 head 만 검사한다. 그 결과가 통합 근거가 되는지는
  ce-agent-kit 이 head 일치로 판정한다.
- `cirun.go:97` 의 중첩 입장 거절은 프로필에 admission 이 있으면 걸린다. 모드가 `required`(빈 값 포함,
  `internal/config/ci.go:151`)면 정책이 없어도 거절한다. `when-policy-configured` 이고 자식 환경에 정책이
  없을 때만 그 앞의 `not_configured` 경로를 탄다. drain 은 `HeldLease` 로 이 경로를 쓰지 않는다. 단계가 부르는
  admission `dva ci` 가 이 경로로 빠지지 않도록 drain 은 쓴 policy 경로를 단계 환경의 `DVA_RESOURCE_POLICY` 로
  넣는다(`--policy` 로만 받아도, `internal/cli/resource_policy_path.go`).

관련: devenv TASK-215, devenv TASK-220, devenv MON-007, `decisions/621-host-slot-serialization.md`,
`docs/ci-resource-admission.md`, `docs/ci-resource-recovery.md`, `docs/ci-budget.md`.

## Completion Criteria

- [ ] 요청 기록 CLI 와 요청 레코드 형식이 문서에 적힌다 | verify: `rg -q -F 'dva resource request' docs/ci-resource-admission.md`
- [ ] drain 의 CLI·schedule 형식·종료 코드가 문서에 적힌다 | verify: `rg -q -F 'dva resource drain' docs/ci-resource-admission.md`
- [ ] 대기 목록 명령이 문서에 적힌다 | verify: `rg -q -F 'dva resource pending' docs/ci-resource-admission.md`
- [ ] 결과 기다리기 명령이 문서에 적힌다 | verify: `rg -q -F 'dva resource wait' docs/ci-resource-admission.md`
- [ ] `dva resource wait` 는 레코드를 바꾸지 않고, 끝난 요청이면 곧바로, 아니면 끝날 때 `dva resource request` 와 같은 문서·종료 코드로 끝나며, 없는 요청 ID 는 2(`unknown_request`), 시간 초과·신호는 4, 풀지 못하거나 양수가 아닌 `--timeout` 은 2(`invalid_timeout`), 저장소 오류는 5 이고, `DVA_DEADLINE` 에 끊기지 않아 124 를 내지 않는다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 기록은 어떤 프로필 단계도 시작하지 않고, 레코드는 `statedir.HostRoot()` 아래에 잠금과 rename 으로 쓰인다 | verify: human — 단위 시험의 실행 기록을 확인한다(시험은 대기열·CI·사용자가 돌린다)
- [ ] 같은 열쇠의 살아 있는 요청과 끝난 결과는 새 요청을 만들지 않고, `--rerun` 은 열쇠마다 1회뿐이며, 같은 저장소의 다른 작업 트리에서 같은 커밋·상대 경로·프로필을 요청하면 같은 요청 ID 를 받고 실행은 한 번이고, 대문자 head 는 소문자 head 와 같은 열쇠이고, `${VAR}` 나 꼭대기 밖 파일로 `env_file` 목록이 다르면 다른 열쇠다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] schedule 파일의 스키마·파일 검사·검증 규칙(`version`·`timezone`, 창 덮음·겹치지 않음, `closed` 하나 이상, 유예 하한, 모든 기간 값 양수, `watchdog_interval` ≤ 30s, `max_attempts` ≥ 1, `try_wait` ≤ `aging_interval` − 2s, 두 번 있는·없는 시각의 Δ 부호와 `ZoneBounds` 시점)이 구현된다 | verify: human — schedule 검증 시험의 결과를 확인한다
- [ ] drain 은 환경 변수(`DVA_FILE`·`DVA_CI_SUPERVISOR`·`DVA_RESOURCE_SUPERVISED`·`DVA_CI_PARENT_RUN` 포함)·policy·schedule 오류나 `max_heavy` < 1 이면 아무것도 바꾸지 않고, 두 번째 drain 은 `already_running` 이며, 멈춤 상태(`self_quarantined` 포함)와 종료 코드가 위와 같고, 멈춤 문서의 `exit_code` 가 종료 코드와 같고 요청 명령도 1·2·5, 결과 기다리기도 1·2·4·5 를 타입 종료로 내며, `--dry-run` 은 상태·lease·작업 트리를 바꾸지 않는다 | verify: human — 단위 시험의 실행 기록을 확인한다
- [ ] drain 의 입장은 `background` 이고 class 가 위 규칙을 따르며, 대기 항목이 `try_wait` 보다 오래 남지 않는다 | verify: human — 입장 시험의 결과를 확인한다
- [ ] `HeldLease` 실행은 프로필 입장·host_slot 입장을 하지 않고, 영수증에 `request` 와 `held` 입장을 남긴다 | verify: human — drain 실행 영수증 1건과 시험 결과를 확인한다
- [ ] `HeldLease` 실행의 단계 프로세스 그룹이 lease 에 증거로 남고 `worker_limits` 가 적용되며, 정리 미확인이면 drain 이 lease 를 quarantine 하고 작업 트리를 남긴다(신호로 멈출 때도) | verify: human — 정리 미확인 시험과 lease 상태를 확인한다
- [ ] OCI·`child_ci` 프로필은 `unsupported_admission`, 조건이 안 맞는 `host_slot` 프로필은 `host_slot_policy` 로 `skipped` 다 | verify: human — 프로필 분류 시험의 결과를 확인한다
- [ ] claim ID 가 실행 전에 레코드와 짝 파일에 남고, 이전 drain 의 흔적 정리가 짝 파일의 claim 상태에 따라 작업 트리를 지우거나 남기며, 남긴 경로의 요청은 `pending` 그대로다(레코드가 지워진 뒤에도) | verify: human — 충돌 복구 시험의 결과를 확인한다
- [ ] `busy`·대기 한계·재확인 거절 뒤 drain 이 같은 요청을 다시 꺼내지 않고 멈춘다 | verify: human — 경합 시험의 결과를 확인한다
- [ ] 꺼냄 조건·입장 직후 재확인·벽시계 감시(B 에서만 끊음)가 위와 같다 | verify: human — 창·부하·경계 판정 시험의 결과를 확인한다
- [ ] 결과 대응 표의 모든 줄과 `max_attempts` 처리가 구현된다 | verify: human — 결과 대응 시험의 결과를 확인한다
- [ ] drain 작업 트리가 모든 결과 뒤 지워지고, 정리는 `HostRoot()/drain/worktrees/` 아래만 건드리며 quarantine 된 요청의 트리는 남긴다 | verify: human — 임시 저장소 시험의 결과를 확인한다
- [ ] 죽은 drain 이 남긴 작업 트리 등록과 반쯤 만든 트리(짝 파일 쓰기 뒤, `worktree add` 중·뒤), git 이 지우지 못하는 트리(claim 이 비었거나 `Ended` 이거나 놓여 없는 것, 읽기 전용 디렉터리 포함)가 다음 요청을 `skipped` 로 만들거나 `pending` 에 묶지 않고, 남긴 경로의 요청은 `worktree_retained` 를 기록하고 drain 은 `worktree_retained`(3)로 멈추며, `workload_state` `unknown` 으로 복구된 claim 의 트리와 영수증을 읽지 못한 트리는 지우지 않되 스윕이 놓은 claim(기계 증거 영수증)·운영자 `recover`(`RecoveryEvidence`) 영수증이나 영수증 없는 claim 의 트리는 지우고, 영수증의 `schema` 가 다르거나 64 KiB 를 넘으면 남기고, `--dry-run` 은 실제 실행이 남길 경로만 `retained` 에, 그에 따른 `stop_reason` 을 읽기만 해서 보이고, 남은 `<h>.claim.tmp` 가 다음 짝 파일 쓰기를 막지 않고, 3 에서 남기거나 이 drain 이 지우지 못하고 남기거나 4.0 에서 건너뛴 뒤 0 으로 멈출 상태는 `worktree_retained` 와 `stop_reason`·`retained` 가 되되 이 drain 의 quarantine 으로 일부러 남긴 트리만 있으면 `self_quarantined` 그대로이며, 꼴이 틀린 claim ID 와 이름이 다른 항목은 지우지 않고 남은 `<h>.claim.tmp` 는 지우며, 실패한 `add`·`skipped` 의 트리는 다음 후보 전에 지워지고, `pending` 은 요청마다 마지막 시도 이유를 보이고, `docs/ci-resource-recovery.md` 가 남긴 트리를 지우는 운영자 절차를 적으며, `worktree add` 의 일시 실패는 시도 횟수 안의 `unknown` 이다 | verify: human — 충돌 복구 시험의 결과를 확인한다
- [ ] drain 작업 트리 경로는 공통 디렉터리로 정해지고, sparse-checkout 이 켜진 작업 트리는 `sparse_checkout` 으로 `skipped` 이며, LFS 내용을 받지 못한 `add` 는 `worktree_add_failed` 다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 root 가 head 의 디렉터리가 아니거나 요청이 찾은 설정 파일이 head 에 없으면 `ignored_input` 이고, drain 이 찾은 설정 파일이 레코드의 글자 경로와 다르면(조상의 `dva.yml`) `config_drift` 로 `skipped` 이되 링크 아래의 `HostRoot()` 와 커밋된 설정 링크는 `config_drift` 가 아니며, head 기준 목록에서 없음인 필수 env 파일은 요청이 `env_incomplete`(2)로 거절하고(작업 사본에서 지웠거나 내용이 잘못된 커밋된 파일은 받는다), 한 입력이 여러 규칙에 걸리면 정한 순서를 따르며, `cat-file -Z` 답의 `blob` 만 있음이고 `tree`·`commit`·`submodule` 은 없음이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 작업 트리 밖 설정(`config_outside_head`, 설정·덮어쓰기·모듈 파일의 심볼릭 링크 포함)·서브모듈·`env_file` (위치, 있음) 목록의 차이(`env_file_drift`, `${VAR}` 와 선택 파일의 있음 포함, 요청 root 가 회수된 뒤에도)는 꺼내기 전에 `skipped` 이고, head 에 없는 꼭대기 안 입력(`env_file`·끌어낸 덮어쓰기 파일·모듈 파일, 스테이지만 한 파일, 무시된 심볼릭 링크와 경로 중간의 무시된 디렉터리 링크 포함, `--follow-symlinks` 로 본 head 기준)과 drain 에서 다르게 풀릴 `env_file`(꼭대기를 벗어나는 상대 경로, 밖을 가리키는 커밋된 링크, 꼭대기 안을 가리키는 절대 경로)은 요청이 레코드 없이 `ignored_input` 으로 돌려주되 커밋된 디렉터리 링크를 거친 head 의 입력은 받아들이고, 입력 검사는 열쇠를 만들기 전에 합쳐질 요청에도 매번 돌고 중복 규칙과 `--rerun` 상한은 잠금 안에서 다시 보며 검사에서 끝난 요청은 `--rerun` 몫을 쓰지 않으며, 프로세스를 띄우기 전 실패한 단계(`launch_failed`)만 있는 결과는 `unknown` 이다 | verify: human — 설정·입력 분류 시험의 결과를 확인한다
- [ ] 요청과 drain 은 저장소 밖(`/` 포함)에서도 `git cat-file -h` 로 `-Z` 를 시험하고, 없으면 요청은 root·head 검증 전에 2(`config_error`), drain 은 아무것도 바꾸지 않고 2 로 끝난다 | verify: human — 단위 시험의 사례와 실행 기록을 확인한다
- [ ] 요청 기록 명령의 종료 코드(root·head 검증 실패 2 `invalid_request`, 설정 오류 2, 내부 오류 1 은 문서 없음)와 꼭대기 밖 설정 거절(심볼릭 링크를 푼 경로)이 위와 같다 | verify: human — 요청 시험의 결과를 확인한다
- [ ] `pending` 은 상태를 바꾸지 않고, 보존 기간이 지난 끝난 레코드는 drain 이 지운다 | verify: human — 단위 시험의 실행 기록을 확인한다

# 비동기 요청의 검증 목적과 대체 범위

`--queue-purpose required`(필수)와 `--queue-purpose user`(사용자 지정)는
프로필의 자동 만료와 대체를 막는다. `optional`은 선택 검사다. 목적을 생략하면
기존 프로필 정책을 유지한다. 생략한 과거 요청을 선택 검사로 추정하지 않는다.
접수와 목록·상세 JSON의 `queue_purpose`, `queue_series`는 최초 접수 값을 나타낸다.
실행 키는 바뀌지 않는다. 같은 키와 같은 명시적 선택 시리즈의 반복 제출은 잠금 안에서
기존 요청 ID를 반환하며 합류 횟수를 늘리지 않는다. 다른 시리즈나 필수·사용자 지정·목적 미지정
요청이 같은 키에 합류하면 해당 요청을 자동 정리하지 않는다.

`queue explain`은 대기 중인 요청의 `replacement_retention_reason`에 목적,
합류 이력, 대체 설정, 소유자 또는 실행·보류 이력 중 확인된 사유를 표시한다.
`requires_pair_verification`은 요청 자체에서 막는 사유를 찾지 못했다는 뜻이다.
새 요청과의 범위·기준·조상 관계 및 잠금 안 재검사는 별도로 필요하며 대체를
승인하거나 예약을 취소하지 않는다.

[일반적인 고정 커밋 보존 규칙](ci-queue-observations.md)에는 명시적으로 대체를 요청한 경우만 예외가 있다.
이 저장소의 `full`은 `queue_allow_series: true`로 같은 작업의 후속 후보를 묶을 수 있다.
별도 프로필 없이 실행 키를 공유한다. 이 설정은 `purpose`가 없거나 `feedback`이고 `fresh`가 거짓일 때만 쓸 수 있다.
브랜치 자동 대체나 만료는 켜지지 않는다. 기존
`purpose: feedback`과 `queue_supersede_pending: true` 조합도 시리즈를 허용한다.
호출자가 `--queue --head <전체 SHA> --queue-purpose optional --queue-series <이름>`을
함께 지정하면 같은 Git 공통 디렉터리의 다른 작업 트리에서도 같은 이름의 선택 검사끼리
대체할 수 있다. 이름은 같은 검증 의무를 공유하는 작업 단위마다 고유하게 정한다.
영문·숫자로 시작하는 1~64자의 영문·숫자·점·밑줄·하이픈만 쓰며 비밀값을 넣지 않는다.

추적 파일은 지정한 커밋과 일치해야 한다. fresh·rerun·동기 대기는 허용하지 않는다.
소유자, 프로필, 하위 프로젝트, 상대 경로, 설정 경로, 비교 기준, 객체 형식과 환경 입력이
같아야 한다. 같은 브랜치의 두 요청이 모두 optional이면 집중 시간대나 그 경계에서
실행·자원 대기 시간이 부족해 보류한 요청도 대체할 수 있다.
시도·claim·합류 전 `preclaim_hold: cpu_load`는 기본 정책의 명시적 선택 시리즈와
`latest-pending`·`latest-only`에서 대체를 막지 않는다. 후자만 `yield_budget`도 허용한다.
부하 문구만 남은 기록은 보존한다.
만료·prune 조건과 조상 관계·이력·잠금 안 재검사는 유지한다.

`dva ci queue summary --json`에서 대기 중인 요청의 누적 원인을 확인한다.

- `pending_pressure`는 같은 로컬 저장소·상대 경로·프로필·하위 프로젝트·비교 기준을 한 범위로 센다.
  `multi_head_scopes`는 여러 커밋이 쌓인 범위 수다. 범위마다 HEAD별 첫 요청은
  `distinct_heads_within_scopes`, 나머지는 `additional_same_head_requests`에 집계한다.
  식별 정보가 부족하면 `missing_identity`로 분리한다. 실행 환경과 검사 설정까지 비교하지 않으므로
  같은 HEAD여도 중복 제거 가능 여부는 따로 확인한다.
- `pending_pressure.purpose_audit`는 최초 접수 기록이 없거나 목적이 불일치한 건과 에이전트가
  제출한 사용자 지정 요청을 구분한다. `user_via_agent_unknown_trigger`는 `user_via_agent` 중
  제출 계기가 불명인 건수다. 이 집계로 사용자 의사를 추정하거나 보호를 해제하지 않는다.
- `pending_history.cpu_hold_requests`는 실행 전 CPU 부하 보류가 명시된 요청을 한 번씩 센다.
  그중 `cpu_hold_pair_checks`는 후속 요청과의 비교가 필요한 건수다. 다른 보류 이력이나 합류로
  보호되는 요청은 포함하지 않는다. 두 지표 모두 취소 권한이나 실행 결과를 의미하지 않는다.

예를 들어 같은 범위의 선택 검사에 `develop`의 1부터 5까지를 순서대로 접수하면
모두 대기 중일 때는 5만 남는다. 1이 실행 중이면 1은 계속 실행하고 5만 대기한다.
비교 기준이 달라지거나 이전 커밋이 새 커밋의 조상이 아니면 서로 대체하지 않는다.

대체된 요청은 `cancelled`로 남는다. 새 기록은 `show --json`의 `superseded_by`에
바로 다음 요청 ID를 저장한다. `dva ci queue explain <요청 ID> --json`은 구기록의
정해진 취소 문구에서도 ID를 읽는다. `list --review`의 비교는 작업 트리별이다.
`summary --json`의 `retained_superseded_by_final_state`는 대체로 취소된 원래 요청마다
연결을 따라 마지막 요청의 상태를 집계한다. 연결이 끊기거나 순환하면 `unresolved`로 센다.
후속 검사가 성공해도 이전 커밋의 통과 증거로 쓸 수 없다.

같은 명시적 선택 시리즈에서 이미 대체된 실행 키를 다시 제출하면, 저장된
`superseded_by` 연결이 같은 범위와 환경의 대기·실행 중인 후속 요청까지 이어질 때만
기존 취소 결과를 반환한다(`finished`, `cancelled`, 종료 코드 1). 새 요청은 만들지 않는다.
연결이 없거나 후속 요청이 끝났으면 일반 접수 규칙을 따른다. 필수·사용자 지정 요청에는 적용하지 않는다.

프로필별 자동 처리와 강제 교체는 [대기열 정책](ci-queue-policy.md)을 참조한다.

## 요청 출처와 실행 장비

작업 중 빠른 검사는 저장소가 허용하는 `dva ci dev` 또는 `dva ci commit`을
직접 실행한다. 커밋마다 자동으로 예약하지 않는다. 비동기 예약이 필요한 필수·사용자
지정·선택 검사는 실제 의무에 따라 `--queue-purpose`를 명시한다.

새 제출 기록의 `intake_path`는 `explicit_head`(명시 커밋),
`checkout`(현재 작업본), `wait_handoff`(동기 대기 만료 후 인계)를 구별한다.
기록이 없는 이전 요청은 추정하지 않는다. 이 값은 출처 관찰용이며 의무·합류·취소
자격을 판정하지 않는다. 대기 인계는 검사가 통과했다는 뜻이 아니다.

`dva ci queue list --sources --json`은 보존 중인 제출과 중복을 제거한 요청 수를
따로 집계한다. 기본은 대기·실행 중인 요청이고 `--all`은 보존 중인 종료 기록도 포함한다.
`--repository dva`, `--runtime codex`, `--host mst`, `--task <작업 ID>`, `--profile commit`을 조합해
정확히 일치하는 출처를 조회한다. 누락된 값은 `unknown`으로 조회한다.
`--review`와 함께 쓰지 않는다. 한 요청에 여러 출처가 있으면 그룹별 요청 수의 합은
전체 요청 수보다 클 수 있다. 실행 횟수는 이 수치로 계산하지 않는다.

`local_repositories`는 같은 필터에 일치한 요청을 로컬 복제본별로 한 번씩 센다.
기록된 Git 공통 디렉터리의 SHA-256 해시를 사용하므로 삭제된 작업 트리와 과거 요청도
집계할 수 있다. 공통 디렉터리가 없으면 `unknown`이다. 연결 작업 트리는 같은 복제본에
속하고 별도 복제본은 구분된다. `pending` 내림차순으로 표시하며 `--all`의 `requests`에는
종료된 요청도 포함한다. 텍스트의 `local`은 해시 앞 12자리이며 JSON은 전체 해시를 제공한다.

각 복제본에서 대기 중인 요청만 최초 접수 후 24시간 이상(`pending_24h_or_more`),
시각 누락·미래(`pending_age_unknown`), 마지막 처리 사유(`pending_last_drain_reasons`),
예상 자원 등급(`pending_estimated_classes`), 최초 제출 목적(`pending_original_purposes`)으로
집계한다. 마지막 사유는 현재 장비 상태와 다를 수 있다. 필터에 합류자만 일치해도
최초 목적을 표시하므로 `optional` 건수로 취소 가능 여부를 판단하지 않는다.

- `list --json`의 `submitter`는 최초 제출이다. `show <ID> --json`의 `submissions`는
  신규 접수(`recorded`), 다른 의무의 합류(`joined`), 같은 선택 시리즈의 재제출(`repeated`)을
  접수 잠금 안에서 요청과 함께 기록한다. 거부와 종료 결과 재조회는 포함하지 않는다.
- 요청마다 첫 관측과 최근 31건을 남기고 초과 건수는 `submissions_dropped`에 기록한다.
  집계의 `dropped_in_matching_requests`는 일치한 요청 전체의 누락량이다.
  과거 기록에 새로운 합류만 남아도 최초 제출자를 추정하지 않는다.
  이전 버전의 DVA가 요청을 다시 저장하면 새 관측 필드가 유실될 수 있다.
- `drain_attempts[].worker`는 실행권을 획득한 시점의 작업자 종류, 호스트명, OS, 아키텍처,
  DVA 버전·리비전, 시도 번호를 기록한다. 단순 대기에는 붙지 않는다. 실행 성공은 결과로 확인한다.

출처는 호출자가 제공하는 진단용 정보다. 승인, 스케줄링, 실행 키, 취소 여부를 결정하지 않는다.
브랜치는 현재 로컬 브랜치가 요청 커밋을 가리킬 때만 기록한다. `repository_local_id`는
실행 기록과 같은 Git 공통 디렉터리 해시이고 `worktree_hash`는 요청 작업 트리 경로의 해시다.

| 입력 | 기록 규칙 |
|---|---|
| `GIT_WORK_HOST` | 요청 장비 ID. 없으면 전역 Git `ce.workHost`를 확인한다. |
| `DVA_CI_RUNTIME` | codex, claude, hermes, opencode, gemini, terminal, ide, scheduler, git-hook, ce 중 하나. 미지정 시 Codex·Claude 표시 또는 CE_TASK_ACTOR, AI_AGENT, GIT_WORK_ACTOR를 확인한다. |
| `DVA_CI_ORCHESTRATOR` | herdr를 실행 도구와 구분한다. |
| `DVA_CI_SESSION_ID` | 없으면 해당 도구의 CODEX_THREAD_ID 또는 CLAUDE_SESSION_ID를 사용한다. 256바이트 이내의 값만 SHA-256 해시로 보존한다. |
| `DVA_CI_TASK_ID`, `DVA_CI_REPOSITORY_ID` | 명시한 ID가 우선한다. 작업 ID는 CE_TASK_ID로도 전달할 수 있다. |
| `DVA_CI_TRIGGER` | manual, agent, pre_commit, pre_push, integration, post_integration, deployment, scheduled, retry, recovery. 실행 영수증의 queue_drain 등과 구별한다. |
| `PIPECHAIN_BUILD_ID`, `GITLAB_CI=true` | CI 출처를 우선하며 빌드 ID와 CI_PIPELINE_ID를 기록할 수 있다. |

기본 체크아웃과 detached HEAD를 포함해 누락된 저장소 ID는 요청 커밋의
`.ce/task-runtime.yaml`에서 읽는다. 요청 커밋을 가리키는 로컬 브랜치의 연결 작업 트리에서만
CI 외부일 때 설치된 CE의
`ce task context show --json` 결과가 지원하는 스키마이고 루트, Git 공통 디렉터리,
브랜치가 모두 일치할 때만 누락된 작업 ID를 채운다. 조회 실패나 시간 초과는
접수를 막지 않는다. 저장소 ID가 없는 기록은 `--repository unknown`으로 함께 조회한다.

ID에는 영문·숫자로 시작하는 96자 이내 영문·숫자·점·밑줄·하이픈만 쓴다.
비밀값이나 자유 형식 설명을 전달하지 않는다. 출처 수집은 프롬프트, 명령행, 원격 URL,
환경 전체를 저장하지 않는다.

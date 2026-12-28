# 비동기 CI 요청 (`dva ci --queue`)

`dva ci [profile] --queue [--subproject <이름>] [--fresh] [--head <commit>] [--base <commit>] [--rerun]`은 CI
요청만 저장한다. `DVA_CI_SUPERVISOR`·`DVA_DEADLINE` 없이 [drain](ci-queue-drain.md)까지
`pending`이다. 동기 대기는 [`--queue --wait`](ci-queue.md)를 쓴다.

`admission` 프로필에 `queue_prepare: make queue-prepare`를 선언하면 비동기 drain이 새 작업 트리에서
프로필 시간·자원 한도 안에 `queue-prepare` 단계를 먼저 실행한다. 실패하면 검사를 건너뛴다.
직접 실행과 동기 실행은 준비를 생략한다.

[실행 주체](ci-queue.md)는 `dispatch.queue_owner`로 확인한다.
Pipechain이 실행 중인 단계는 로컬 큐에 다시 접수할 수 없다.

프로필의 [`queue_junit` 설정](ci-queue-junit.md)으로 작업 트리 정리 전에 JUnit XML을 보존할 수 있다.

Docker가 필요한 프로필은 `queue_requires_docker: true`로 선언한다. 비동기 drain은
기존 결과에 합류하지 못한 경우 자원 확보 전에 호스트 환경의 `docker info`를 최대 5초간 확인한다.
실패하면 해당 drain에서 Docker 요청을 `docker_unavailable`로 보류하고 다른 후보를 계속 본다.
실행 횟수는 차감하지 않으며 다음 drain에서 다시 확인한다. 직접 실행·동기 대기·dry-run에는 적용하지 않는다.
단계별 환경 설정, 이미지나 컨테이너 기동까지 검증하지는 않는다.

## 선택 검사 접수 시 CPU 부하 확인

호출 환경에서 `DVA_CI_OPTIONAL_LOAD_POLICY=skip`을 설정하면 명시적으로
`--queue-purpose optional`을 지정한 새 로컬 heavy 요청에만 `DVA_CI_SCHEDULE`의
비동기 CPU 부하 기준을 적용한다. 기본값은 `queue`다. 기존 요청 합류와 완료 결과가
우선한다. CPU 부하로 생략하면 ID 없이 `state: skipped`, `reason: optional_cpu_load`,
종료 코드 1을 반환한다. 검사 성공이나 추후 실행 예약을 뜻하지 않는다.

필수·사용자 요청, 목적 생략, light, 재실행, 원격 공유 및 동기 대기 인계에는 적용하지 않는다.
설정 오류는 거부한다. CPU 측정 불가, 다른 자원 제약과 시간대 제한은 기존 drain이 판단한다.

## root와 commit

- root는 현재 디렉터리(symlink를 푼 경로)에서 위로 찾은 `dva.yml`의 디렉터리다. `DVA_FILE`은
  쓰지 않는다. 실행할 drain이 요청자의 환경을 보지 못하기 때문이다.
- commit은 root가 든 Git 작업 트리의 `HEAD`, 또는 `--head`로 준 전체 객체 이름(sha1 40자,
  sha256 64자)이다. 짧은 이름이나 `HEAD` 같은 이름은 받지 않는다.
- `--head`가 없으면 작업 트리의 추적 파일이 그 commit과 같아야 한다. 다르면 `dirty_worktree`다.
  커밋하거나 `--head`로 commit을 정한다.
- `--base`는 같은 Git 저장소의 전체 비교 기준 커밋 SHA를 받는다. 작업자는 이 값을
  `DVA_BASE`에 주입하고 영수증의 `request.base`에 기록한다. `queue_base_required: true`인
  프로필은 비동기 요청에 이 옵션이 필요하다.

## 입구 검사 순서

앞의 검사에 걸리면 거기서 끝난다. 거절은 레코드를 남기지 않는다.

1. 플래그 모양: `--queue=false`, `--queue` 없는 `--wait`·`--head`·`--rerun`, `--queue`와
   `--lookup`·`--dry-run`·`--plan`·`--static-only`·`--project`, `--wait`와 `--head`·`--rerun`,
   `--wait` 없는 `--schedule`, 빈 `--head`. 문서 없는 오류이고 종료 코드 1이다.
2. 환경: `DVA_FILE`, `DVA_CI_PARENT_RUN`(다른 `dva ci` 안), `DVA_RESOURCE_SUPERVISED` 중 하나라도
   있으면 `invalid_request`(2).
3. `git cat-file`이 `-Z`를 지원하지 않으면 `config_error`(2).
4. `dva.yml`을 찾지 못하면 `config_error`(2).
5. root·commit 검증(작업 트리가 아님, commit 형식·존재)에 걸리면 `invalid_request`(2). root가
   그 commit의 디렉터리가 아니면 `ignored_input`(1, 상태 `skipped`).
6. `--head`가 없을 때 더러운 작업 트리는 `dirty_worktree`(2).
7. 요청한 commit의 설정을 읽은 뒤 차례로: 설정 오류(읽기 실패, 모르는 subproject, 프로필 풀이 실패, 풀리지 않거나
   읽을 수 없는 `env_file`)는 `config_error`(2), `admission` 블록이 없는 프로필은
   `admission_required`(2), 꼭대기 밖 설정은 `config_outside_head`(2), commit에 없는 입력은
   `ignored_input`(1), 없는 필수 `env_file`은 `env_incomplete`(2).

## 설정 입력

drain처럼 요청도 그 commit의 설정 파일(`dva.yml`, `dva.override.yml`, `.sb/dva/` 모듈)로
판정하며 작업 트리는 쓰지 않는다. 설정은 모두 그 commit에 일반 파일로 있어야 한다.

- 경로나 symlink를 푼 경로가 작업 트리 꼭대기 밖이면 `config_outside_head`다. commit 안에서
  symlink인 입력도 같다.
- 작업 트리에는 있는데 commit에 없는 입력(추적하지 않는 override 등)은 `ignored_input`이고,
  출력의 `paths`에 그 경로를 적는다.
- 요청자 작업 트리의 [CI 환경 파일](ci-queue-policy.md#ci-환경-파일) 위치·존재 여부·SHA256을
  레코드와 요청 키에 넣는다.

## 요청 키와 중복

요청 키는 [`--queue --wait`의 키](ci-queue.md#같은-요청의-공유-single-flight)와 같다. root의
절대 경로가 없으므로 같은 저장소·같은 commit의 다른 worktree는 같은 요청이 된다. 키의 한계도
같다.

- 일반 프로세스 환경 변수는 키에 없다. 같은 키로 합친 요청은 처음 요청자(비동기면
  drain)의 환경에서 나온 결과를 받는다. `--base`를 주면 그 SHA도 키의 일부가 되며
  단계별 재사용도 이 값을 검사한다. 해당 요청은 version 2 레코드로 보존된다.
- Git 입력 digest는 파일 권한 비트 전체를 잰다. 권한이 다른 worktree끼리는 키가 같아도
  digest가 달라 결과를 공유하지 않는다.

| 같은 키의 마지막 요청 | `--rerun` 없음 | `--rerun` |
|------|------|------|
| 없음 | 새 요청 (`recorded`) | 새 요청 (`recorded`) |
| `pending`·`running` | 그 요청 (`live`) | 그 요청 (`live`) |
| `pass` | 그 결과 (`finished`) | 그 결과 (`finished`) |
| `fail`·`unknown`·`skipped`, 요청 1개 | 그 결과 (`finished`) | 새 요청 (`recorded`) |
| `fail`·`unknown`·`skipped`, 요청 2개 | 그 결과 (`finished`) | 그 결과, `reason: rerun_limit` |

첫 시도 전 취소만 제외하고 한 키에 두 번까지 요청할 수 있다.
시도 이력이 있는 취소는 위 표의 `unknown`과 같은 재시도 제한을 적용한다.

`dva ci queue cancel <요청 ID> [--reason 사유] [--json]`은 본인의 실행권 없는
`pending` 요청만 `cancelled`로 종료한다. 사유는 UTF-8 한 줄 512바이트 이내로
남긴다. 종료 0은 취소 확인(반복 가능), 2는 거부, 5는 저장소 오류다.
취소는 통과가 아니다.

## 출력과 종료 코드

`--json`이면 문서 하나를 낸다.

```json
{"request_id": "20261205T010203Z-0123abcd", "intake": "recorded", "state": "pending", "exit_code": 0}
```

레코드가 있으면 `request_id`, `receipt`, [`replacement`](ci-queue-target.md)를, 무시된 입력이면 `paths`를 포함한다.
`warnings`의 `pending_review_incomplete` 또는 `interruption_incomplete`는 접수 후
교체·중단이 미완료임을 뜻한다. 중복 제출을 멈춘다.
종료 0의 pending·running은 통과가 아니다.

| 종료 코드 | 경우 |
|------|------|
| 0 | `pending`·`running`·`pass` |
| 1 | `fail`·`unknown`·`skipped`(`ignored_input` 포함), 플래그 모양 오류, 내부 오류(뒤 둘은 문서 없음) |
| 2 | 상태 `rejected`: `invalid_request`, `config_error`, `dirty_worktree`, `admission_required`, `config_outside_head`, `env_incomplete` |
| 5 | 상태 `error`: `store_error`(요청 저장소를 읽거나 쓰지 못함) |

## 요청 저장소

레코드는 `~/.local/state/sb/dva/requests/<요청 ID>.json`에 쓴다(`HOME`·`XDG_STATE_HOME`과
무관하게 UID의 홈). 디렉터리는 0700, 파일은 0600이며 현재 사용자 소유가 아니거나 symlink인
파일은 읽지 않는다. 쓰기는 배타 잠금(`lock` 파일의 flock), 읽기는 공유 잠금 아래에서 하고,
5초 안에 잠금을 얻지 못하면 `store_error`다. 쓰기는 임시 파일을 fsync한 뒤 rename한다. 요청 ID는
`yyyymmddThhmmssZ-<8자리 hex>`(UTC 요청 시각)다.

레코드는 요청 키, 프로필, subproject, fresh, root, 작업 트리 꼭대기와 그 안 상대 경로, Git common
dir, commit, 설정 경로, `env_file` 목록, 추정치(admission class, `wait_timeout`, 프로필
`timeout`, 선언한 `admission.cores`), 상태, 시도 횟수, drain 기록을 담는다. 코어 수를 선언하지
않은 프로필은 추정치에 `cores`가 없고 class 기본값을 쓴다([대기열 몫](ci-resource-admission.md#대기열-몫)).

### 레코드 복구

읽지 못하는 레코드가 하나라도 있으면 저장소는 그 레코드를 건너뛰지 않고 막힌다. 요청, 넘김,
`list`, `show`가 모두 `store_error`(5)로 끝나며 `detail`에 그 파일 경로를 적는다. 까닭은 읽기
실패, 0600 현재 사용자 소유 일반 파일이 아님, JSON 오류, 파일 이름과 다른 ID, 다른 레코드 판이다.

1. `detail`의 경로를 연다. 판이 이 dva보다 새로우면 그 레코드를 쓴 새 dva로 바꾼다. 지우지 않는다.
2. 현재 사용자 소유 파일의 권한 비트만 다르면 `chmod 600 <경로>`로 되살릴 수 있다.
3. 그 밖에는 그 파일 하나만 지운다(`rm <경로>`). 그 요청은 사라지므로 필요하면 다시 요청한다.
   다른 레코드, `lock` 파일, 디렉터리는 지우지 않는다.

## 조회: `dva ci queue list`·`show`

[요청 조회와 대기시간](ci-queue-observations.md)에서 목록·상세 조회, 종료 코드, 합류 비율과 대기시간 해석을 확인한다.

`queue`는 `dva ci`의 하위 명령이므로 `status`·`logs`처럼 프로필 이름으로 쓸 수 없다.

## 기다림 끝의 넘김

`--queue --wait`가 기다림 한계에 닿아 프로필을 실행하지 못하면, 그 요청을 버리지 않고 이
입구에 넘긴다. 넘김은 동기 요청의 키를 만든 commit과 프로필, subproject, `--fresh`를 쓰고, 언제나
더러운 작업 트리를 검사하며 `--rerun`은 쓰지 않는다.

```json
{"reason": "queue_wait_ended", "detail": "dva ci queue wait ended before the profile could run ...", "handoff": {"request_id": "…", "intake": "recorded", "state": "pending"}, "exit_code": 1}
```

`handoff`는 위 출력의 필드와 같다. 같은 키의 요청이 이미 있으면 그 ID를, 더러운 작업 트리처럼
넘김이 거절되면 ID 없이 까닭을 보인다. 이 호출은 결과를 받지 못했으므로 종료 코드는 어느 쪽이든
1이다. 나중 세션은 `dva ci queue show <요청 ID>`로 확인한다.

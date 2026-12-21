# drain의 창 경계와 결과 대응

[비동기 CI 요청 drain](ci-queue-drain.md)이 heavy 요청을 다음 `focus` 창 앞에서 끝내는 규칙과,
실행 결과마다 요청 상태·시도 횟수·drain의 다음 동작을 적는다. 창 파일 형식은
[실행 창과 창 질의](ci-queue-schedule.md)를 본다.

## 한도와 경계

- heavy는 프로필 `admission.class`가 `heavy`인 요청이다.
- L은 유효 한도(`wait_timeout` + 프로필 `timeout` + `grace`), R = L − `wait_timeout`은 lease를 잡은 뒤
  실행에 남는 시간(`timeout` + `grace`)이다.
- B는 지금 뒤 처음 시작하는 `focus` 창의 시작(7일 앞까지)이다. heavy에만 쓰고, 실행을 끊는 곳도 B
  하나다. `open`·`load` 창의 끝은 경계가 아니고, 부하 조건은 시작할 때만 본다.

## 꺼냄 조건

후보는 둘 다 맞아야 꺼낸다.

1. 창 질의와 같은 `Gate(지금, heavy, L, 호스트)`가 시작을 허락한다. heavy는 그래서 지금 + L ≤ B다.
   `focus` 창의 heavy, `load` 창의 부하 초과, [light 예외](ci-queue-schedule.md) 밖의 스왑 초과는 여기서 보류되고, 그 이유가 시도
   기록의 이유다. heavy가 아닌 요청은 B를 보지 않는다.
2. heavy면 지금 + W + R ≤ B다. `min_wait`이 `wait_timeout`보다 길면 1만으로는 보장되지 않으므로
   따로 본다. 맞지 않으면 이유 `window_boundary`로 보류한다.

입장 대기 한계 W는 다음과 같다.

| 창 | W | 입장 시도 |
| --- | --- | --- |
| `open`, heavy | max(`wait_timeout`, `min_wait`, B − 지금 − R) | `Acquire` 한 번 |
| `open`, heavy가 아님 | max(`wait_timeout`, `min_wait`) | `Acquire` 한 번 |
| `load`·`focus` | max(`wait_timeout`, `min_wait`) | `try_wait`마다 끊고 `retry_interval` 쉬며 되풀이 |

`focus` 창의 heavy는 꺼내지 않으므로 입장하지 않는다. W와 그 기한, 창은 꺼낼 때 정해지며 flight
잠금을 잡는 데 든 시간이 W를 늘리지 않는다. 열린 창 밖에서는 시도마다 먼저 `Gate`(남은 W + R)를
본다. 창이 거절하면 `contended`, 호스트가 거절하면 `load_high`로 요청을 되돌리고 멈춘다. W 안에
lease를 잡지 못하면 `contended`다(`detail`은 `no admission within <W>`).

## `exceeds_window`

heavy의 max(L, `min_wait` + R)이 지금부터 7일 안에서 heavy가 시작해 B 전에 끝낼 수 있는 가장 긴
구간보다 길면, 어느 시각에 시작해도 끝내지 못하므로 `skipped`(이유 `exceeds_window`)다. 이미 들어선
비-`focus` 구간은 지금부터 잰다. 비교는 «더 길면»이라 꼭 같으면 구간이 시작하는 순간에만 꺼낼 수
있다. 해석된 `timeout`이 0이면 이 이유로 내지 않는다.

창의 벽시계 시각은 날마다 같지만 실제 길이는 DST로 바뀐다. 가을에 시계를 되돌리는 밤은 한 시간
길므로, 그 밤에만 맞는 한도는 그 밤 7일 전부터만 꺼낼 수 있고 다른 날에는 `exceeds_window`다.

## 입장 뒤 재확인

lease를 잡고 레코드에 claim을 남긴 직후 `Gate(지금, heavy, R, 호스트)`를 다시 본다. 이 순간이
실행의 시작이므로 R만 남는다. 거절되면 lease를 끝내고 작업 트리를 지운 뒤 요청을 `pending`으로
되돌리고, 창 거절이면 `contended`, 스왑·부하·읽지 못한 표본이면 `load_high`로 멈춘다. 둘 다 거절하면
창이 정한다.

## 벽시계 감시

heavy 실행만 감시한다. `watchdog_interval`마다 벽시계를 읽어, 실행을 시작할 때의 B에 닿았으면 실행을
취소하고 그 시도 기록의 `mode`에 그때 창을 남긴다. Go 타이머는 단조 시계라 macOS 잠자기 동안 멈출
수 있어 벽시계와 견준다. `DVA_DEADLINE`으로 끊지 않는다(그 결과는 `timed_out`이다).

- 첫 단계가 시작한 뒤 끊기면 금지 창에 걸친 실행으로 센다: `unknown`, 이유 `window_boundary`, 시도에
  넣는다.
- 첫 단계 전에 끊기면 `pending`으로 되돌리고 `contended`로 멈춘다.
프로필 제한에 걸리면 `dva ci queue show <요청 ID> --json`의 `drain_attempts[].detail`에
`timed_out` 단계의 이름과 각 단계가 실행된 시간을 기록한다. 병렬 단계의 시간은 겹칠 수 있다.
단계 기록이 없으면 이름을 추정하지 않는다. 기존 시도에는 소급하지 않는다.

- 영수증이 `succeeded`·`skipped`·`stale`·`timed_out`이나 취소된 단계 없는 `failed`면 감시가 실행이
  끝난 뒤에 발동했어도 영수증대로 기록한다. `timed_out`은 프로필 실행 제한으로만 생긴다. 감시가 끊은
  실행은 `canceled`다. 예외로, 단계 사이에 끊겨 취소된 단계가 남지 않은 실행은 로그 닫기에 실패하면
  `failed`가 되어 영수증대로 기록된다. 반대로 fail-fast나 checkpoint 실패로 취소된 단계가 있는
  `failed`는 감시가 끝난 뒤에 발동했어도 `window_boundary`로 기록된다.
- heavy가 아닌 실행은 `focus` 창에도 돌므로 끊지 않는다. 프로필 `timeout`이 그 상한이다.

## 시간 초과 후 재시도 간격

프로필 시간 초과로 대기열에 돌아온 요청은 `retry_queued_at`부터 첫 재시도에는 실행 제한의
절반, 다음부터는 실행 제한 한 번만큼 기다린다. 실행 시 확인한 제한을 우선하며 입장 대기 시간은 더하지 않는다.
이 동안 다른 후보를 계속 보고, 보류만으로 대기 시작 시각이나 시도 횟수를 바꾸지 않는다.
`drain --dry-run --json`에서 `timeout_backoff`와 재시도 가능 시각 `retry_not_before`를 확인할 수 있다.
필수·사용자 지정·fresh·합류가 확인된 요청에는 적용하지 않는다. 목적 미기록 요청에도 간격은 적용하되
기존 시도 상한을 유지한다. 재대기 시각이 없거나 미래인 경우, 실행 제한을 알 수 없는 경우는 간격을 두지 않는다.

## 선택 검사의 반복 시간 초과

같은 요청의 연속 두 실행에서 프로필 제한에 걸린 단계 이름 집합이 같으면 두 번째
결과를 `unknown`으로 종료한다. 명시적 `optional`이고 합류가 없다고 기록된 일반 요청만
해당한다. 필수·사용자 지정·목적 미상·fresh 요청, 합류가 있거나 불명확한 요청은 기존
상한을 따른다. 영수증 경로나 단계 정보가 없으면 일찍 종료하지 않는다. 대기 시간과
단계 순서는 비교하지 않는다. 다른 원인으로 시도를 소비하면 연속 기록은 초기화된다.
`drain_attempts[].detail`의 `retry stopped`가 조기 종료 근거다. 검증 통과로 처리하지 않는다.

같은 커밋이어도 직접 실행과 큐 작업트리의 파일 권한이 다르면 합류하지 않을 수 있다.
입력 지문은 실행 비트 외의 접근 권한도 포함한다. 권한에 따라 검사 결과가 달라질 수
있으므로 합류를 위해 파일 권한을 바꾸지 않는다.

입력 변경으로 무효가 된 검증은 직전 시도도 같은 요청에서 `stale`이었고 서로 다른 두 영수증 경로와
직전 재대기 시각의 기록이 남아 있으면 `unknown`으로 종료한다. 이전 실행기의 첫 무효 원인은
알 수 없을 수 있다. 두 번째가 소스 식별자 변경이거나 근거가 부족하면 기존 상한을 따른다.
요청 목적과 검증 의무는 그대로 유지하며 수정 후 새 후보의 검증 결과를 확인한다.

예약 drain의 유휴 복구는 기존 사용자 지정·필수 요청 외에도 1시간 이상 기다린
`latest-pending` 브랜치의 선택 요청을 고려한다. 같은 사용자 소유의 미실행·미합류 요청 중
교체 이력 조건을 충족한 경우에 한한다. 명시적 시리즈와 fresh는 제외한다.
기존 자원 안전 조건과 관측 한 번당 한 건 제한은 유지한다.

## 결과 대응

«시도»는 `max_attempts`에 세는 시도 횟수에 넣는지다. 위 예외 외에 상한 미만의 `unknown`은 같은 ID로
`pending`이 되고 이 drain에서는 다시 꺼내지 않는다.

| 결과 | 요청 상태(이유) | 시도 |
| --- | --- | --- |
| 영수증 `succeeded` | `pass` | 넣음 |
| 영수증 `failed`, 프로세스를 띄운 뒤 `failed`·`timed_out`인 단계가 있음 | `fail` | 넣음 |
| 영수증 `failed`, 실패 단계가 모두 띄우기 전에 실패(`launch_failed`) | `unknown`(`launch_failed`) | 넣음 |
| 영수증 `failed`, 실패 단계가 없음(내부 오류, `canceled` 단계뿐) | `unknown`(`failed`) | 넣음 |
| 영수증 없이 실행 오류 | `unknown`(그 오류) | 넣음 |
| 영수증 `timed_out`·`stale`, 첫 단계 뒤 `canceled` | `unknown`(그 상태) | 넣음 |
| 감시가 B에서 끊음(첫 단계 뒤) | `unknown`(`window_boundary`) | 넣음 |
| 이전 drain이 남긴 `running` | `unknown`(`drain_lost`) | 넣음 |
| `worktree add` 실패 | `unknown`(`worktree_add_failed`) | 넣음 |
| 영수증 `skipped` | `skipped`(그 SkipReason) | 넣지 않음 |
| 동기 실행의 `done` 기록을 받음 | 영수증대로 `pass`·`fail`(`joined`) | 넣지 않음 |
| 꺼냄 조건 밖, `flight_busy` | `pending`, 다음 후보 | 넣지 않음 |
| `busy`, 대기 한계, 창 거절(시도 사이·재확인), 첫 단계 전 감시 | `pending`, `contended`로 멈춤 | 넣지 않음 |
| 시도 사이·재확인의 부하·스왑 초과 | `pending`, `load_high`로 멈춤 | 넣지 않음 |
| 첫 단계 전 신호 | `pending`, `signaled`로 멈춤 | 넣지 않음 |
| 그 밖의 [drain 거름 이유](ci-queue-drain.md#처리-순서)와 `exceeds_window` | `skipped`(그 이유) | 넣지 않음 |

`join_check_error`, `quarantine_blocked`, `store_error`, `config_error`, `self_quarantined`의 멈춤은
[멈춤 상태와 종료 코드](ci-queue-drain.md#멈춤-상태와-종료-코드)를 본다.

## 기록 필드

- 영수증 단계의 `launch_failed`(값이 있을 때만): 단계가 프로세스를 띄우기 전에 실패했다. 자원
  lease의 launch 기록(`BeginLaunch`, 상태 잠금 1초)이나 프로세스 시작 자체의 실패다.
- 시도 기록(`drain_attempts[]`)의 `mode`(값이 있을 때만): 감시가 실행을 끊은 때의 창이다.

## 단계 환경

drain은 쓴 정책 경로를 단계 환경의 `DVA_RESOURCE_POLICY`로 넣는다. `--policy`로만 받았어도 단계가
부르는 admission `dva ci`는 같은 정책으로 입장하고, 정책 없는 경로로 빠지지 않는다.

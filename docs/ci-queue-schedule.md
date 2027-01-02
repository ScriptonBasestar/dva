# CI 실행 창 (schedule)과 창 질의

[`dva ci --queue --wait`](ci-queue.md), 비동기 대기열과 `dva ci queue window`가 같이 쓰는 시간대별
실행 규칙(devenv ADR-0013)이다. 파일 경로는 `--schedule <절대 경로>`, 없으면 `DVA_CI_SCHEDULE`이다.

## schedule 파일

자원 정책과 별도 파일이며 같은 검사를 거친다(절대 경로, symlink 아님, 현재 사용자 소유
일반 파일, 64KiB 이하). 알 수 없는 필드나 여러 값을 거부한다. 다음은 예시다.

```json
{
  "version": 1,
  "timezone": "Asia/Seoul",
  "windows": [
    {"start": "02:00", "end": "08:00", "mode": "open"},
    {"start": "08:00", "end": "09:00", "mode": "load"},
    {"start": "09:00", "end": "16:00", "mode": "focus"},
    {"start": "16:00", "end": "02:00", "mode": "load"}
  ],
  "load": {"max_load5_per_cpu": 0.25, "max_swap_used_bytes": 8589934592},
  "grace": "5s",
  "min_wait": "1m",
  "try_wait": "30s",
  "retry_interval": "1m",
  "watchdog_interval": "10s",
  "retention": "168h",
  "max_attempts": 3
}
```

- 창은 하루의 모든 분을 정확히 한 번 덮어야 하고 `focus` 창이 하나 이상 있어야 한다. 시작은
  포함, 끝은 제외이며 끝이 시작보다 이르면 다음 날로 이어진다. 시간대 데이터는 바이너리에
  들어 있다. 일광 절약 시간에 두 번 오는 시각은 앞의 것, 건너뛰는 시각은 건너뛴 구간의 끝이다.
- `mode`: `open`은 창 조건 없이 시작, `load`는 부하 조건을 만족할 때 시작, `focus`는 heavy를
  시작하지 않고 light는 시작한다.
- `load`: `max_load5_per_cpu`는 `load` 창에서만, `max_swap_used_bytes`는 모든 창에서 본다. 둘 다
  미만이어야 시작한다.
- `load.allow_light_pressure_recovery`의 기본값은 `false`다. 켜면 스왑 한도에 걸린 light만
  현재 압박을 확인한다. [안정된 경고 예외](ci-queue-policy.md#메모리-경고-중-제한-실행) 외에 메모리 경고, 디스크·프로세스 여유 부족, 관측된 스왑 급증이나
  필수 측정 실패가 있으면 보류한다. 증가율은 같은 프로세스에 비교할 표본이 있을 때만
  판단한다. 첫 표본에서는 현재 상태를 사용한다. CPU 한도와 heavy 조건은 그대로다.
  새 키를 쓰기 전에 DVA를 갱신한다.
- `load.allow_heavy_swap_recovery`의 기본값은 `false`이고 `load.allow_light_pressure_recovery`가 필요하다.
  켜면 비동기 처리기가 새 스왑 쓰기가 멈춘 것을 확인한 heavy를 [한도 이상에서도 시작](ci-queue-aging.md#스왑-잔량만-남은-장비의-heavy-실행)한다.
- 기간 값은 모두 양수 Go duration이다.
  - `grace`: 중단 유예. 2.75s 이상이며 유효 한도에만 들어간다.
  - `try_wait`: 열린 창 밖 입장 시도 한 번의 대기. 자원 정책 `aging_interval`보다 2s 이상 짧아야 한다.
  - `watchdog_interval`: 벽시계 감시 간격. 30s 이하다.
  - `min_wait`·`retry_interval`·`retention`과 정수 `max_attempts`(1 이상)는 비동기 대기열의 drain이
    쓴다(dva TASK-639·640). 동기 경로도 같이 검사해 모든 경로가 같은 파일만 받는다.

## 시작 판정

시작 시점에만 본다.

| 조건 | 결과 |
|------|------|
| heavy 요청이 `focus` 창 안 | 보류 |
| heavy 요청의 지금 + 유효 한도가 다음 `focus` 시작을 넘음 | 보류 |
| 호스트 부하를 읽을 수 없음 | 보류 |
| swap 사용량 ≥ `max_swap_used_bytes` (모든 창) | 보류. light 복구·[heavy 잔량 확인과 유휴 실행](ci-queue-aging.md) 예외 |
| heavy의 현재 장치 압박(macOS·Linux) | 스왑 한도 미만이어도 메모리 경고, 디스크·프로세스 여유 부족, 급격한 스왑 증가, 압박 조회 오류면 보류 |
| `load` 창에서 5분 load / CPU 수 ≥ `max_load5_per_cpu` | heavy 보류. light는 선택 한도 `max_light_load5_per_cpu`(기본 한도 이상)를 우선 적용 |
| 그 밖 | 시작 |

비동기 drain은 light의 프로필 `timeout`이 0초 초과 10초 이하이고 코어가 1개(기본값 포함)일 때
CPU 한도를 건너뛸 수 있다. 유효한 표본, 한도 미만의 스왑, 정상 장치 압박 확인이 필요하다.
커밋의 설정과 임대, 실행 직전 장비 상태를 다시 확인한다. 보조 작업, `--queue --wait`와
`queue window`는 기존 한도를 적용한다.

유효 한도는 admission `wait_timeout` + 프로필 `timeout` + `grace`다. `--queue --wait`의 heavy
요청은 지금부터 max(`--wait`, 7일) 안의 어느 시작 시각에서도 다음 `focus` 창 전까지 유효 한도를
채울 수 없으면 기다리지 않고 바로 거부한다. 이미 시작된 비-`focus` 구간은 지금부터 센다. 시간은
실제 시간이라 일광 절약 시간이 끝나는 밤은 한 시간 길다. 오류는 "cannot start before its wait
ends"다. 보류된 `--wait` 요청은 30초마다 다시 판정하며, root 차례를 받은 직후에도 한 번 더
판정한다.

## 창 질의 (`dva ci queue window`)

```sh
dva ci queue window --class <light|heavy> --wait-timeout <기간> --execution-timeout <기간> \
  [--schedule <경로>] [--policy <경로>] [--json]
```

예약 실행기는 `dva resource run`과 같은 기간을 넘긴다. `--wait-timeout` 기본값은 5m이고
`--execution-timeout`은 필수다. 정책 경로는 `--policy` 또는 `DVA_RESOURCE_POLICY`다.

schedule과 정책의 `aging_interval`로 `try_wait`를 검사하고 유효 한도
L = `--wait-timeout` + `--execution-timeout` + `grace`와 호스트 표본으로 지금의 시작 조건만 판정한다.
읽기 전용이며 프로젝트 설정, 요청 기록과 임대 상태는 읽지 않는다. 실제 입장은
[`dva resource run --queue-share`](ci-resource-admission.md#대기열-몫)가 담당한다.

문서(`--json`이면 한 줄 JSON):

| 필드 | 뜻 |
|------|----|
| `start` | 지금 시작할 수 있는지 |
| `mode` | 지금의 창 `open`·`load`·`focus` |
| `reason` | 보류 까닭(시작 가능이면 없음) 또는 거절 이유 이름 |
| `effective_limit` | 유효 한도 L |
| `next_focus_start` | 다음 `focus` 창 시작 시각(RFC 3339), 거절이면 null |
| `host` | `load5`·`cpus`·`swap_used`, 읽지 못했으면 `error` |
| `state`·`detail` | 거절일 때만: `rejected`와 오류 글 |
| `exit_code` | 아래 종료 코드 |

텍스트는 `window <mode>: start (effective limit <L>, next focus <시각>)`, 보류는
`window <mode>: held: <까닭> (...)`, 거절은 `window rejected reason <이름>: <오류>`다.

종료 코드(0이 아니면 실행기는 시작하지 않는다):

- 0: 지금 시작할 수 있다.
- 6: 보류. 판정은 됐고 까닭은 `reason`이다. 6은 dva의 다른 종료에 쓰이지 않으므로 `window`가 없는
  옛 dva의 실패(1)를 보류로 잘못 읽지 않는다.
- 2(`state: rejected`): `config_error`는 schedule·정책이 없거나 읽을 수 없거나 잘못됨, `try_wait`
  검사나 유효 한도 계산이 거절함. `invalid_request`는 `--class`나 기간 값이 없거나 잘못됨.

0·2·6 밖의 코드는 판정이 아니라 실패이므로 실행기는 실패로 기록한다. 이미 시작한 작업이 `focus`
창에 닿을 때의 처리는 이 명령의 범위가 아니다. drain의 처리는
[drain의 창 경계와 결과 대응](ci-queue-drain-outcomes.md)을 본다.

## 현재 장비 조건 조회

[요청별 부하 비교](ci-queue-projection.md)는 실행에 영향을 주지 않는다.

대기 건이 있으면 `dva ci queue summary`의 `current_host_gate`는 공통 조건을,
`classes.light`와 `classes.heavy`는 같은 표본의 등급별 판정과 보류 사유를 표시한다.
준비된 짧은 light 요청이 CPU 예외를 충족하면 `classes.light`와 공통 조건이 열릴 수 있다.
`queue explain`은 해당 요청의 실행 제한과 코어 수로 판정한다.
`pending_last_drain_reasons`는 과거 기록이다. `open`이어도 요청별 시간과 자원 입장은
별도로 확인한다. 설정·장비 표본 조회 실패 시 `unavailable`로 표시하고 집계는 유지한다.
`pending_purposes`는 최초 요청의 목적(required, user, optional, unknown)별 건수다.
합류한 요청의 의무나 취소 가능 여부는 이 수치로 판단할 수 없다.

## 일시적 부하 재확인

비동기 drain만 자원 점유 없이 회차당 한 번 재확인한다.

- `load`는 CPU만 과부하일 때 대기 후보가 모두 heavy면 heavy 기준, 그 외엔 light 기준을 쓴다.
  두 한도 사이에서는 light부터 살핀다.
- 선택 전 스왑 한도에 걸리면 준비된 light·등급 미상은 light 기준, heavy만 있으면
  허용 창에서 heavy 기준으로 재확인한다.
- 후보 선택 후 스왑·장치 압박으로 보류되면 `open`·`load`와 비동기 heavy를 허용한
  `focus`에서 heavy 기준으로 재확인한다.

간격은 max(`watchdog_interval`, 5초), 한도는 min(`retry_interval`, 1분)이다.
`load`와 비동기 heavy의 `focus` CPU 보류는 주기 1분 이상, 대기 1시간 이상이면 최대 5분 관찰한다.
준비된 후보가 heavy뿐이고 첫 시도를 1시간 이상 기다린 경우, CPU 부하와 메모리 경고가
겹쳐도 같은 창에서 회복을 관찰한다. 경고 중에는 heavy를 시작하지 않는다.
light가 준비되면 해당 기준으로 전환한다.
재시도는 재등록부터 세며 시각 미상·제외·재시도 유예 요청은 뺀다.
macOS에서는 5분 관찰 종료 5초 전에만 `iostat`을 호출한다. 누적 행을 제외한 1초 표본
두 개 모두 유휴 CPU가 큐 몫 이상이면 측정 포함 최대 10분까지 관찰한다.
일찍 회복하면 측정하지 않고 측정 실패 시 연장하지 않는다. 유휴율은 실행 허가에 쓰지 않는다.

취소·양보·창 변경 시 중단한다. 연속 두 표본이 기준을 충족하고 스왑이 늘지 않으면
후보를 다시 읽고 시간대·부하·임대를 재검사한다. 후보 확인 전 종료하면 요청별 사유는
과거 값이다. 현재 조건은 `dva ci queue explain <요청 ID>`로 본다.

[집중 시간대 정책](ci-queue-policy.md)

# CI 대기열 (`dva ci --queue`)

`dva ci <profile> --queue <wait>`는 같은 root를 다른 실행이 쓰고 있을 때 `busy`로 끝나지 않고
최대 `<wait>` 동안 차례를 기다린다. 같은 요청이 동시에 여러 개 오면 한 번만 실행하고 모든
요청이 그 결과를 받는다. 여러 에이전트 세션이 같은 검사를 요청하는 경우를 위한 명시적
opt-in이며, 플래그 없는 `dva ci`는 [CI 프로필](53-ci-profiles.md)대로 기다리지 않는다.

## 전제

- 프로필이 `admission`을 선언하고 `DVA_RESOURCE_POLICY`가 설정되어 있어야 한다. 대기열로
  실행하는 모든 run은 [로컬 자원 입장](ci-resource-admission.md)의 host lease도 기다린다.
  `when-policy-configured` 프로필이라도 정책이 없으면 `--queue`는 거부한다.
- 다른 `dva ci` 실행 안(nested)과 composition child에서는 거부한다. 부모가 자식을 기다리는
  동안 자식이 부모를 기다리는 교착을 막기 위해서다.
- `--lookup`, `--dry-run`, `--plan`, `--static-only`와 함께 쓸 수 없고 `<wait>`는 양수여야 한다.

## 같은 요청의 공유 (single-flight)

요청 키는 정규화한 root 경로, receipt 디렉터리, 프로필 이름, 해석된 프로필 정의 전체,
`--subproject`, fresh 여부, 그리고 실행 전에 잰 Git 입력 digest(receipt attestation과 같은
값)다. 키가 같은 요청은 flight 락 하나를 두고 줄을 선다.

1. 처음 락을 잡은 요청(leader)이 기록을 `pending`으로 쓰고 프로필을 실행한다.
2. leader의 `Run`이 최종 receipt를 쓴 뒤 상태가 `succeeded`나 `failed`이면 기록을
   `done <run ID>`로 바꾸고 락을 놓는다.
3. 기다리던 요청은 락을 잡은 뒤 아래를 모두 만족할 때만 그 결과를 자기 결과로 받는다(joined).
   - 기록이 `done <run ID>`이고 그 receipt가 같은 root·프로필·subproject·fresh 값이다.
   - receipt 상태가 `succeeded`나 `failed`이다.
   - attestation이 있고 실행 전후 digest가 같으며, 받는 시점에 다시 잰 digest와도 같다.
4. 하나라도 어긋나면(leader가 죽어 `pending`이 남음, timeout·취소·`stale`, 그 사이 입력 변경)
   그 요청이 새 leader가 되어 직접 실행한다.

joined 요청은 leader의 report와 같은 종료 코드를 돌려주고 새 receipt를 쓰지 않는다. 출력의
`queue` 필드(`role`: `leader`/`joined`, `waited`)로 구분하며, 이 필드는 명령 출력에만 있고
receipt에는 없다. Git 밖 root처럼 attestation을 낼 수 없는 경우에는 공유하지 않고 차례만
기다린다.

## root 차례 기다리기

leader만 root별 queue 락을 잡은 뒤 실행한다. 그래서 같은 root의 서로 다른 요청은 host
lease를 쥔 채 root를 기다리지 않고 queue 락에서 차례를 기다린다. 대기열 밖의 `dva ci`가
root나 `locks` 공유 락을 잡고 있으면 `busy`를 받은 뒤 같은 대기 예산 안에서 다시 시도한다.
`nested`·`composition_child` 충돌은 기다리지 않고 그대로 오류다.

## 시나리오

| 상황 | 결과 |
|------|------|
| 같은 root·같은 입력·같은 프로필 요청 5개 | 실행 1회, 5개 모두 같은 결과 |
| 서로 다른 worktree, 같은 내용 | root가 달라 공유하지 않는다. heavy 입장 슬롯이 순서를 정하고, 저장소 범위 재사용을 선언한 step은 공유 캐시를 쓴다 |
| 같은 root, 입력이 바뀜 | 키가 달라 차례로 각각 실행 |
| leader 실행이 timeout·취소 | 기다리던 요청이 직접 실행 |

## 대기 예산

`<wait>`는 대기열에서 보내는 시간만 제한한다. 실행이 시작되면 프로필 `timeout`과 admission
`wait_timeout`이 그대로 적용된다. 예산이 끝나면 그 요청만 "queue wait ended" 오류로 끝나고,
이미 시작한 다른 요청의 실행은 계속된다.

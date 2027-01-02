# 통합 검사의 실행 위치

`dva ci route --head <SHA> --base <SHA> --json`은 깨끗한 저장소 루트에서
현재 커밋과 그 조상 커밋을 비교한다. `ci.contract: standard`와
`integrate`의 `admission` 선언이 필요하다. 이 명령은 요청마다 `all`로 커밋 쌍을 고정한다.
통합 후 비동기 요청에는 [일반 대기열 정책](ci-queue-backlog.md)을 적용한다.
응답은 `dva-ci-route/1`이며 `head`, `base`, `decision`, `request_id`, `reason`을 포함한다.

- `reuse`는 동일 요청의 성공 기록이다. 저장소, 환경 파일, 커밋 쌍, 실행 엔진,
  프로필, 입력 지문과 표준 계약의 전체 성공 결과를 대조한다. `fresh: true`도
  같은 요청의 결과만 확인한다.
- `local`은 새로운 필수 요청의 접수 또는 기존 요청의 진행 상태다. 같은 인자로
  다시 조회하면 같은 ID를 반환한다. `--request-id <ID>`를 함께 주면 해당 요청만
  확인하며 기록이 사라지거나 입력이 달라지면 실패한다. 실제 시작은 drain이 입장을 재확인한다.
- `failed`는 종료된 실패나 검증할 수 없는 기록을 뜻한다. 자동 재실행은 없다.
- `remote`는 로컬이 막혔고 관측한 원격 여유가 있을 때의 선택이다.
  `--remote-running N --remote-pending N --remote-limit N`을 함께 지정한다.
  실행 중인 수와 대기 수의 합이 한도보다 작아야 한다.
- `wait`는 양쪽 여유가 없거나 원격 관측이 없는 경우다. `remote`와 `wait`는
  요청 ID가 비어 있다. 호출자가 대기 상태를 저장하고 다시 조회하거나 원격
  예약을 관리한다. 선택 결과 자체에는 원격 실행 권한이나 예약이 없다.

로컬 판단은 `--schedule` 또는 `DVA_CI_SCHEDULE`과 `--policy`,
`DVA_RESOURCE_POLICY`, `~/.config/dva/resource-policy.json` 순서의 정책을 읽는다.
시간대, 부하, 자원 점유와 로컬 대기 요청을 확인한다. 관측에 실패하면 로컬
접수를 보류한다. 검증 결과는 실행 위치 선택과 별개로 확인한다.

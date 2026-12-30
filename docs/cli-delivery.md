# CLI 전달 계약 확인

[`engineering.json`](../engineering.json)은 Go CLI `dva`를 선언한다. `make build`가 `cmd/dva` 의존 그래프의 순환 참조와 Go internal 접근 경계를 확인한다.
설치 시에는 `dva version --json`의 커밋과 실제 설치 파일 해시를 기록한다.

## 에이전트 인터페이스 범위

선택 계약의 대상은 아래 두 묶음의 로컬 조회다. 조회는 외부 네트워크나 대상 상태를 변경하지 않는다.
예전 상태 디렉터리 `~/.local/state/dva`만 있으면 그 경로를 계속 쓴다. 새 경로로 바꾸려면 실행 중인 DVA가
없을 때 직접 `~/.local/state/sb/dva`로 옮긴다. 두 경로가 함께 있으면 저장소 오류로 끝난다.
v0.6.0은 옛 경로를 새 경로로 옮기므로, 옛 경로를 쓰는 동안 v0.6.0과 이 버전을 함께 실행하지 않는다.

### 명령 목록

고정한 engineering-definer의 CLI 출력 표준 v2에 따라 모든 명령은 등록할 때 출력 정책을 선언한다.
CI의 `TestCommandOutputContracts`는 실제 명령 트리에서 정책 누락, 공통 옵션·단축 옵션 가림,
인자 해석 주체의 불일치를 검사한다. 에이전트 인터페이스 검증 범위는 명령 목록과 아래 CI 조회다.
[정보량과 배치](../USAGE.md#json-정보량과-배치)의 네 조합을 실제 CLI 프로세스로 비교한다.
같은 정보량에서 들여쓰기만 바꿔도 파싱한 값과 종료 상태는 같아야 한다.
기존 선언의 `agent_interface.compact`는 요약 형식을 뜻한다.

`dva manifest --json`과 `dva manifest --llm`은 로컬 설정을 읽는다.
설정 파일을 찾지 못하거나 읽지 못하면 오류와 비영 종료 코드로 구별한다.
`--llm`은 명령 목록을 표시 한도로 요약하며 `--json`은 전체 결과를 제공한다.
같이 지정하면 `--json`이 우선하고 `DVA_OUTPUT=llm`보다 명시 선택이 우선한다.
종료 코드 0은 조회 성공이며 목록이 비어 있어도 성공이다.

명령 목록·설명·플래그는 manifest와 개별 `dva <command> --help`에서 확인한다.
설정에 따라 실행 가능한 실제 대상과 접근 경로는 호출 전에 다시 확인한다.
manifest 자체에는 승인이 필요하지 않으며 자식 명령의 실행 권한을 부여하지 않는다.
명령별 필수 입력과 변경 영향은 [사용법](../USAGE.md)의 해당 명령을 확인한다.

### CI 계획·대기열·결과

| 목적 | 명령 | 읽는 값 |
|---|---|---|
| 진입점 확인 | `dva ci --list --json` | `optional_profiles`. 표준 CI를 선언한 프로젝트는 `contract`, `required_entrypoints`도 있다 |
| 실행 전 계획 | `dva ci <프로필> --plan` | `profile.steps`, `dispatch`. 에이전트 요약에서도 모든 단계와 실행 예산을 유지한다 |
| 전체 계획 | `dva ci <프로필> --plan --json` | 환경 변수 이름과 재사용 선언을 포함한다. 단계의 환경 값은 가린다 |
| 대기 현황 | `dva ci queue list --json` | `requests`. 비어 있으면 빈 배열이다 |
| 통계 요약 | `dva ci stats --summary --max-rows 3` | 전체 상태와 제외 건수, 표시할 하위 검사 순위. [필드 선택](ci-history-recorded-ranking.md#통계-요약과-필드-선택) |
| 이력 요약 | `dva ci history --llm`, `ci show`, `ci compare` | 이력의 상태 집계와 각 실행의 단계 상태 수를 보존한다. 생략량은 `omitted` 또는 `display_omitted_*`로 알린다. 전체 관측과 의존 경로는 `--json`으로 확인한다 |
| 현황 요약 | `dva ci queue list --llm` | `states`는 표시 한도와 관계없이 전체를 집계하고 `omitted_groups`는 생략한 묶음 수다 |
| 접수한 요청의 상태 | `dva ci queue show <요청 ID> --json` | `state`. 접수(`pending`)·실행 중(`running`)과 종료를 구분한다 |
| 검증된 판정 | `dva ci queue result <요청 ID> --json` | `outcome`(`succeeded`·`failed`) |

`list`는 기본적으로 대기·실행 중인 요청만 보인다. 끝난 요청의 실패까지 세려면 `--all`을 붙인다.
이때도 저장소에 남아 있는 기록만 센다.
`show`와 `result`의 종료 코드 0은 조회 성공이다. 실패한 CI도 0이므로 `state`와 `outcome`으로 판정한다.
완료 전, 취소, 건너뜀, 결과 미확인, 다른 실행에 합류했거나 영수증을 대조할 수 없는 요청의 `result`는 `result_unavailable`(2)이며
실패로 단정하지 않는다. 없는 ID는 `unknown_request`(2), 저장소 오류는 5다. 연결이 끊기거나
기다리다 멈췄다면 다시 접수하지 말고 접수 때 받은 요청 ID로 조회한다.
ID를 받기 전에 끊겼다면 `list --all`에서 커밋과 프로필로 기존 요청을 먼저 찾는다. 이 조회가 `async` 선언의 범위다.

계획과 상세 조회에는 명령 문자열, 로컬 경로, 처리기의 환경 값(`PATH`·`HOME`·`XDG_CONFIG_HOME`)이 포함된다.
`queue list`의 `--json`과 `--llm`, 오류의 `detail`에도 로컬 경로가 나올 수 있다. 모두 공개 전에 확인한다.
상세 의미는 [요청 조회](ci-queue-observations.md)와 [접수](ci-queue-requests.md)가 정본이다.

### 제외 범위

CI 실행, 요청 접수·취소·정리·처리는 상태를 바꾸므로 이 범위에 포함하지 않는다.
그 밖의 명령, 외부 프로그램의 출력과 파일·영수증도 제외한다.
특히 배치 변경, 복구와 스트리밍은 선언하지 않는다.
`manifest --format`의 JSON/YAML 선택과 그 밖의 형식 동작도 별도 범위다.
`--llm`과 `--json`의 출력은 설정에 기록된 명령과 대상 정보를 포함할 수 있으므로
설정에는 비밀값을 직접 기록하지 않는다. 생성 결과의 공유 범위는 사용자가 정한다.

실제 프로세스 테스트는 합성 설정의 명령 목록과 빈 목록, 표시 한도와 전체
조회, 오류와 종료 상태를 확인한다. CI 조회는 임시 요청 저장소로 접수·실패·취소와
없는 요청의 구분, 요약 한도 밖의 실패 집계, 계획의 환경 값 가림을 확인한다. 결과 요약의 부분 실패·미확인은 합성
입력을 사용하는 별도 단위 검사로 다룬다. 외부 연결 단절이나 복구를 검증했다는
뜻은 아니다.

`make check-component-delivery` 또는 `dva ci component-delivery`로 명시적으로 검사한다.
Git과 uv가 필요하며 아래 입력을 사용한다. 기본 빌드와 일반 CI에는 추가 입력이 필요 없다.

- `ENGINEERING_DEFINER`는 선언에 고정한 `engineering-definer`의 깨끗한 절대 경로다.
- `DEPLOYMENT_DEFINER`는 Make 대상에 고정한 `deployment-definer`의 깨끗한 절대 경로다.
  두 경로는 신뢰하는 checkout을 사용하고 배포 계약의 잠금 환경을 미리 준비한다.
- `DELIVERY_RECORD`는 `deployment-definer:docs/component-delivery.md`에 따른 JSON 파일이다.
  제품과 소스 저장소는 `dva`, 컴포넌트는 `dva`, 소스 커밋은 현재 HEAD로 맞춘다.
  공개 유통은 `distribution`, 설치 대상까지 관측한 경우는 `managed`로 기록한다.

배포 계약의 `check-application`이 구조 선언을 읽어 CLI 전달 기록 검사를 선택한다.
산출물 생성, 게시, 설치, 서명 확인은 별도 절차다.
장비별 기록과 로컬 경로는 커밋하지 않는다.

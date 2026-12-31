# 통합 브랜치 단위 대체

통합 브랜치에 들어간 커밋의 대체 가능한 검사는 작업 트리를 넘어 Git 이력으로 묶는다.
저장소의 통합 브랜치 선언보다 우선하는 검사 대상을 다음처럼 지정할 수 있다.

```yaml
ci:
  queue_target: develop
```

`queue_target`은 저장소 전체에 적용하는 일반 브랜치 이름이다. 원격 이름이나 `refs/`를 붙이지 않으며 `HEAD`는 쓸 수 없다.
프로필의 [대기열 정책](ci-queue-policy.md)이나 `queue_supersede_pending`이 대체를 허용해야 효과가 있다.
요청 키에는 들어가지 않는다. 값은 요청한 커밋의 설정에서 읽으므로 제출하는 체크아웃의 `dva.yml`에는
없어도 된다. 구버전 DVA는 이 키를 거절하므로 제출기와 실행기를 먼저 갱신한다.

`ci.queue_target`이 없으면 요청 커밋의 `.gz-git.yaml`에서 `branch.integrationBranch`를 읽는다.
문자열 `develop`과 목록 `[develop]`은 같다. 여러 후보를 선언하면 로컬 브랜치나
origin 추적 참조가 있는 첫 후보를 선언 순서대로 선택한다. 후보가 여러 개인데 모두 없거나
목록이 비었거나 항목 하나라도 잘못되면 작업 트리 간 대체를 보류한다.
선언이 없을 때의 기본 대상과 구형 요청 재평가는 [대기열 기본 정책](ci-queue-backlog.md)을 따른다.

## 묶음 선택

[고정한 필수 검사](ci-queue-successor.md)와 `user`, `--fresh`, `--rerun`, 동기 대기 후 넘긴 요청은 묶지 않는다.
`--head`로 선택한 커밋은 `latest-pending`이나 `latest-only` 정책일 때만 묶는다.
나머지 요청은 접수할 때 다음 순서로 첫 묶음을 고른다.

| 순서 | 조건 | `group` | 비교 범위 |
|---|---|---|---|
| 1 | `--queue-series`를 지정 | `series` | 같은 Git 공통 디렉터리의 모든 작업 트리 |
| 2 | 로컬 `refs/remotes/origin/<통합 대상>`이 커밋을 포함 | `target` | 같은 Git 공통 디렉터리의 모든 작업 트리 |
| 3 | 커밋이 제출한 체크아웃의 현재 브랜치 끝 | `branch` | 같은 작업 트리 |
| 4 | 해당 없음 | 없음 | 대체하지 않음 |

접수·조회·정기 처리는 로컬 추적 참조만 읽는다. push나 `git fetch`로 참조를 갱신한 뒤 제출한다.
참조가 없거나 조회에 실패해도 접수하며, 추측하지 않고 다음 조건으로 넘어간다.
같은 묶음에서도 소유자, 프로필, 상대 경로, 설정 경로, 비교 기준, 환경 파일이 같고 이전 커밋이
새 커밋의 조상일 때만 대체한다. 환경 파일은 선언 순서대로 위치·존재 여부·SHA256을 비교하며
작업 트리마다 다른 절대 경로는 비교하지 않는다.

`target` 묶음에는 고정한 커밋도 `queue_debounce`·`queue_max_wait`와
[유휴 복구](ci-queue-schedule.md) 조건이 적용된다. 자동 만료 조건은 바뀌지 않는다.

## 통합 전후의 같은 커밋

작업 브랜치에서 접수한 선택 요청이 대기 중일 때 같은 커밋을 통합 후 다시 제출하면,
기존 요청을 `target` 묶음으로 옮기고 제출을 `repeated`로 기록한다. 실행이나 다른 의무의 합류가
있으면 옮기지 않고 합류(`joined`)로 처리한다. 옮긴 뒤 그 요청보다 먼저 접수된 조상을 대체한다.

이미 대체된 커밋을 `target` 묶음으로 다시 제출하면 후속 요청이 대기·실행 중인 동안 원래 취소
결과를 반환한다(`finished`, `cancelled`, 종료 코드 1). 규칙은 [선택 시리즈](ci-queue-purpose.md)와 같다.
선택 요청과 대체할 수 있는 필수 요청에만 적용한다. 구형 `queue_supersede_pending`에서 목적 없이
제출한 요청은 이전 취소를 반환하지 않고 새로 기록한다.

## 통합 후 더 새 커밋을 제출할 때

- 작업 브랜치에서 접수한 로컬 선택 요청은 `latest-pending`·`latest-only`일 때 선언된
  추적 참조를 `pending_target`에 보관한다. 같은 대상의 더 새 요청이 들어오면 새 커밋이
  여전히 추적 참조에 포함되고 이전 커밋이 그 조상인지 확인한다. 검증 범위와 환경이 같고
  실행·합류 이력이 없는 경우에만 이전 요청을 대상 묶음에서 대체한다. 이전 커밋을 따로
  다시 제출할 필요는 없다. 작업 폴더나 브랜치를 지운 뒤에도 Git 공통 디렉터리를 사용한다.
- `pending_target`이 없어도 선택 검사는 접수한 커밋의 설정과 Git 관계를 다시 확인한다.
- 옮긴 요청보다 새로운 요청이 이미 대기 중이면 다음 `target` 제출 때 비교한다.
- 현재 설정을 이전 커밋에 소급하지 않는다.

## 상태 확인

접수 결과, `queue show`, `queue explain`은 저장된 요청의 상태를 `replacement`로 보고한다.
이미 대기 중인 요청을 돌려받으면 이번 제출이 아니라 그 요청의 상태다.

```json
{"replacement": {"enabled": true, "group": "target", "name": "origin/develop"}}
```

`retained_by`는 묶음에 있어도 합류나 실행 이력 때문에 이 요청을 보존한다는 뜻이다.
꺼져 있으면 `reason`과 설명 문장 `message`를 낸다. 요청 기록에는 `replacement_off_reason`으로 남는다.

| `reason` | 뜻 |
|---|---|
| `protected_purpose` | 고정된 `required`나 `user` 요청 |
| `policy_not_enabled` | 프로필과 제출 모두 대체를 켜지 않음. `queue_expire_after`만 있는 경우 포함 |
| `rerun_or_fresh` | `--rerun`이나 fresh 요청 |
| `wait_handoff` | 동기 대기 후 넘긴 요청 |
| `pinned_without_latest_policy` | `queue_supersede_pending`만 켠 프로필을 `--head`로 고정 |
| `not_branch_tip` | `queue_target`이 없고 현재 브랜치 끝도 아님 |
| `not_in_target_and_not_branch_tip` | 통합 브랜치에도 현재 브랜치 끝에도 없음 |
| `target_ref_missing` | 로컬 추적 참조가 없음. `git fetch` 후 다시 제출 |
| `target_lookup_failed` | Git 조회 실패나 5초 초과 |
| `unknown` | 사유를 기록하기 전의 요청 |

## 원 브랜치 기록

제출마다 작업이 시작된 브랜치를 `source_branch`, 근거를 `source_branch_from`에 기록한다.
참고 정보이며 대체나 취소를 결정하지 않는다. 알 수 없으면 필드를 생략하고 텍스트에는 `unknown`을 표시한다.
`queue show`와 `queue explain`은 최초 제출의 값을 보여준다. 다음 순서로 확인하며 전체 한도는 3초다.

1. `git_config`: 로컬 브랜치에 선언한 값. 일반 Git 작업 트리에서는 직접 지정한다.
   `git config branch.<작업 브랜치>.ce-source develop`
2. `ce_task`: CE 작업 트리(`dev/<actor>/<host>/<type>/<slug>`)의 `ce task run-status` 결과.
   브랜치와 작업 트리 경로가 모두 일치할 때만 쓰며 누락된 작업 ID도 채운다.
3. `queue_target`: `target` 묶음의 통합 브랜치.

1과 2는 현재 로컬 브랜치가 요청 커밋을 가리킬 때만 적용한다.

## 정리할 때 원격 추적 참조 갱신

선택 요청을 접수한 저장소의 체크아웃에서
`dva ci queue supersede --keep <후속 ID> --refresh-target --json`을 사용한다.
해당 요청의 origin 통합 브랜치를 조회하고, 필요한 경우 추적 참조 하나를 생성하거나
앞으로 이동한 뒤 일반 대체 조건을 다시 확인한다. 실행 중단 옵션과 함께 쓸 수 없다.
다른 복제본, 원격 조회 실패, 이력 되돌림, 참조 갱신 충돌이면 대체를 시작하지 않는다.
갱신 한도는 30초다. 갱신과 대체는 별도 작업이므로 대체가 거절돼도 갱신한 참조는 유지된다.

## 실행 직전 재확인

실제 drain은 대기 목록을 선택하기 전에 저장된 추적 참조를 다시 확인한다. 작업 트리를
회수한 뒤에도 같은 대상에 통합된 선택 요청의 조상을 대체할 수 있다. 조회와 dry-run은
기록을 변경하지 않는다. 명시적인 로컬 `--head`의 상대 경로 환경 파일은 해당 커밋이
추적하는 경우 그 커밋에서 읽는다. 추적하지 않는 파일은 제출한 작업 트리에서 확인한다.
접수와 `queue explain`의 `retained_env_differences`는 환경 파일이 다른 같은 묶음의
대기 요청 ID와 파일 위치를 보여 준다. 내용과 해시는 표시하지 않는다. 대기 한도로 접수가 거절돼도
거절 결과에 표시한다. 이때 새 요청은 기록되지 않으므로 이후 `queue explain`에는 나타나지 않는다.

[저장소별 한도와 대체 미리보기](ci-queue-capacity.md)

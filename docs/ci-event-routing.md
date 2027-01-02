# DVA 원격 CI 이벤트와 입력

로컬에서는 [공통 절차](ci-workflow.md)에 따라 스테이징한 입력에 `quick`을 한 번만 실행한다.
작업 브랜치를 푸시할 때 추가 로컬 CI를 시작하지 않는다.

## 실행 범위

[작업 브랜치 검사](../.github/workflows/develop.yml)와
[전체 검사](../.github/workflows/ci.yml)는 서로 다른 이름으로 결과를 남긴다.
두 경로 모두 설치된 DVA에 의존하지 않는다. 사용자 결정에 따라 원격 플랫폼 검사는
Linux의 SOPS 두 조합이며 macOS는 [명시적 로컬 검증](ci-macos-local.md)으로 수행한다.
따라서 원격 PR 성공은 macOS 검사의 자동 실행을 뜻하지 않는다.
PR merge ref와 queue SHA 의미는 GitHub의
[pull_request](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request),
[merge_group](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#merge_group)
계약을 따른다.

| 이벤트 | 실제로 검사할 입력 | 정책 |
|---|---|---|
| `dev/**` push | 작업 head SHA | 커밋 제목·문서·`dva.yml` 검사와 lint를 병렬 실행 |
| master·develop push | 통합된 head SHA | 전체 검사, 실패한 SHA는 배포 승인 근거에서 제외. [문서와 설정만 바뀐 push](ci-docs-settings-push.md)는 실행하지 않음 |
| `ci/full/**` push | 명시적으로 전체 검사를 요청한 SHA | 통합 전 전체 CI 증거가 필요할 때 사용 |
| develop·master 대상 PR | GitHub가 준비한 merge ref와 SHA | 기존 기본 checkout 유지; PR head로 치환하지 않음 |
| merge_group checks_requested | merge queue가 준비한 결합 SHA | 별도 이벤트를 연결해 required job 실행 가능하게 함 |
| workflow_dispatch | 선택 ref의 GitHub SHA | 명시적 수동 실행 유지 |

각 job은 checkout 직후 [입력 검사](../scripts/ci-input.sh)로 실제 HEAD와 GITHUB_SHA의
일치를 확인하고 이벤트·ref·SHA를 기록한다. 불일치나 입력 누락은 native 검사 전에
실패한다. workflow가 있다는 사실이 원격 queue의 활성화나 branch protection 채택을
증명하지는 않는다. 실행된 workflow의 입력과 결과는 해당 원격 run에서 확인한다.

job별 실행 상한과 runner 확보 실패의 관찰·재시도 기록은
[Hosted CI 실행 예산](ci-hosted-budgets.md)을 따른다.

## develop 통합

목표 계약에서 `develop`은 PR 없이 작업 브랜치를 fast-forward로 직접 통합한다. push하는 SHA에
`develop-lint`와 `develop-subjects`가 성공해 있어야 한다. 통합 SHA가 작업 브랜치 head와 같으므로
`dev/**` push의 결과가 그 근거다. 통합 자체는 `ce task run-finish`가 수행한다.
실패·취소·검사 누락은 통합을 보류한다. `dev/**` push는 `ci-ok`를
만들지 않으므로 통합 전 필수 검사로 지정하지 않는다. 지정하면 `ci/full/**`에 먼저 push해
전체 CI가 성공한 커밋만 통합할 수 있고, 문서와 설정만 바뀐 커밋은 그 실행도 없어 거절된다.
Dependabot은 기존 업데이트 정책을 따른다. 원격 규칙이 이 계약과 다르면 push가
거절되므로 [설정 기록](ci-required-checks.md)에서 적용 여부를 먼저 확인한다.

이 저장소는 로컬 통합 큐 자동 접수와 [용량 기반 라우팅](ci-route.md)을 사용하지 않는다.
명시적으로 요청한 로컬 검사는 `queue_policy: all`로 보존한다. CE 직접 전달에서
로컬 integrate 미검증 경고가 나오면 해당 SHA의 GitHub Actions `CI` 실행과
`ci-ok`를 확인한다. 실행이 없거나 결론이 나지 않으면 미검증으로 남긴다.
문서와 설정만 바뀐 SHA에는 실행이 없으므로 실행이 있는 가장 가까운 조상을 함께 확인한다.

작업 브랜치의 `develop-subjects`는 전체 이력의 커밋 제목, 문서 구조(`make doc-check`)와
`dva.yml` 문법(`dva validate`)을, `develop-lint`는 포맷과 golangci-lint를 검사한다.
코드가 바뀐 `develop` push에서는 전체 CI가 실행된다. `integration`은 push의 `before`가 `GITHUB_SHA`의 조상이고 `after`가 같은 SHA인지 확인한다.
이후 다른 push가 와도 기준은 바뀌지 않는다. 입력 누락이나 잘못된 조상 관계는 실패다.

`tools/affectedtests --develop`은 이 범위의 선택 사유와 패키지 수를
`affectedtests_selection_v1`에 기록한다. 빈 선택은 실패다. 선택 결과는 관측용이며 문서와
전체 테스트는 기존 CI에서 한 번 실행한다. 중간 push가 대체돼도 최신 트리 전체를 검사한다.

## 중복과 취소

push의 head와 PR·queue의 결합 결과는 서로 다른 입력이다. 같은 브랜치라는 이유만으로
한쪽을 제거하거나 성공으로 표시하지 않는다. task branch는 PR 없이 source로 직접
전달할 수 있으므로 PR 존재를 가정해 push 검사를 생략하지 않는다.

동시성 그룹에는 실행 하나와 대기 하나만 있고, 새 대기가 이전 대기를 대신한다(GitHub
[concurrency](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#concurrency)).
2026-12-08부터(ISSUE-634) push와 수동 실행은 ref마다 한 그룹을 쓰고, PR·merge queue는
이벤트와 ref로 따로 묶는다.

| 실행 | 돌던 실행 | 결과 |
|---|---|---|
| develop·master push | 끝까지 둔다 | 그동안 온 push는 가장 최근 하나만 대기한다. 그 SHA가 앞 commit을 모두 포함하므로 합친 상태로 한 번 더 돈다 |
| `workflow_dispatch` | 같은 ref의 실행을 취소한다 | 강제 실행은 기존 실행을 멈추고 새로 돈다. develop·master push는 돌던 수동 실행을 취소하지 않고, 대기 중인 수동 실행은 더 최신 SHA를 담은 push가 대신한다 |
| `dev/**` 또는 `ci/full/**` push | 같은 경로와 ref의 실행을 취소한다 | 최신 head를 검사한다 |
| PR·merge queue | 같은 이벤트·ref의 실행을 취소한다 | 결합 입력이 달라 push·수동 실행과 섞지 않는다 |

develop의 중간 SHA는 자체 전체 실행 없이 지나갈 수 있다. 최신 실행이 합친 상태를 검사한다.
통합용 검사와 전체 검사는 별도 그룹이다. 실행되지 않은 전체 검사는 성공으로 기록하지 않는다.

## CI 성공 판정

develop의 목표 계약은 작업 브랜치의 `develop-lint`와 `develop-subjects`다. 2027-01-02 조회에서
ruleset은 아직 `ci-ok`와 PR을 요구했다([실제 설정 기록](ci-required-checks.md)). master의
`require-ci`는 기존 `lint`·`test`·`commit-subjects`를 유지한다.
전체 검사에서 `ci-ok`는 모든 작업의 결과가 success일 때만 성공하며 skip과 취소도 거절한다.
unit 테스트는 `unit-test`의 shard들이, 문서·build·통합 테스트·vet은 `integration`이 실행한다.
`test`는 두 job이 모두 success일 때만 성공하므로 master의 필수 check `test`의 의미는 그대로다.
`test`와 `ci-ok`는 skip이 통과로 세지 않도록 `always()`로 실행하며, 취소를 늦추지 않도록 결과 확인만 한다.

## CE 통합 CI 증거

`ci.yml`의 push 실행이 모두 성공한 SHA는 CE 통합 증거로 쓸 수 있다. `dev/**` push는 이
workflow를 시작하지 않으므로 같은 커밋을 `ci/full/**` 브랜치에도 push해야 한다. 문서와 설정만
바뀐 커밋은 그래도 실행이 없을 수 있으며 리뷰로 통합한다. 일부 job만
재실행한 run은 거절한다. 생성·검증·거절 조건과 한계는
[CE 통합 CI 증거](ci-integration-evidence.md)가 정한다.

## 일간·주간·릴리스

이번 적용은 정기 workflow를 자동 등록하지 않는다. 현재 push·PR은 이미 전체 테스트,
플랫폼/SOPS 조합과 릴리스 snapshot을 포함한다. 같은 전체 검사를 일정마다 중복 추가하기
전에 각 일정이 추가로 보장할 내용을 정해야 한다.

| 시점 | 현재 적용 | 재검토 조건 |
|---|---|---|
| 일간 | 미채택, schedule 없음 | 코드 변경 없이 움직이는 SOPS latest 등 외부 조건의 회귀를 정기 감지해야 할 때 |
| 주간 | 미채택, schedule 없음 | 확대 지원 조합·장시간 안정성·반복 flaky 분석 범위를 채택할 때 |
| 릴리스 전후 | 기존 [수동 릴리스 런북](52-manual-release-runbook.md) 유지 | 산출물·공개 검증 요구가 바뀔 때 |

정기 검사를 채택할 때 대상 revision·추가 범위·시간대·유한 예산·중복 처리·실패 알림
담당자를 함께 선언한다. `audit`은 full과 같은 범위의 fresh 실행으로 유지하며 확대
검사 이름으로 재정의하지 않는다. 운영 배포·승격과 서비스 health 조치는 DVA 범위 밖이다.

## 검증

`tools/cilabels`의 회귀 검사가 실제 YAML의 이벤트·job 이름·checkout 입력·취소 키와
입력 검사 연결을 확인한다. 임시 Git 저장소에서 SHA 일치·불일치·입력 누락을 대조한다.
로컬 테스트는 원격 branch protection이나 실제 merge queue run 성공의 증거가 아니다.

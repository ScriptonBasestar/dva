# DVA 원격 CI 이벤트와 입력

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
| `dev/**` push | 작업 head SHA | develop 필수 검사 세 개를 병렬 실행 |
| master·develop push | 통합된 head SHA | 전체 검사, 실패한 SHA는 배포 승인 근거에서 제외 |
| `ci/full/**` push | 명시적으로 전체 검사를 요청한 SHA | 통합 전 전체 CI 증거가 필요할 때 사용 |
| master 대상 PR | GitHub가 준비한 merge ref와 SHA | 기존 기본 checkout 유지; PR head로 치환하지 않음 |
| merge_group checks_requested | merge queue가 준비한 결합 SHA | 별도 이벤트를 연결해 required job 실행 가능하게 함 |
| workflow_dispatch | 선택 ref의 GitHub SHA | 명시적 수동 실행 유지 |

각 job은 checkout 직후 [입력 검사](../scripts/ci-input.sh)로 실제 HEAD와 GITHUB_SHA의
일치를 확인하고 이벤트·ref·SHA를 기록한다. 불일치나 입력 누락은 native 검사 전에
실패한다. workflow가 있다는 사실이 원격 queue의 활성화나 branch protection 채택을
증명하지는 않는다. 실행된 workflow의 입력과 결과는 해당 원격 run에서 확인한다.

job별 실행 상한과 runner 확보 실패의 관찰·재시도 기록은
[Hosted CI 실행 예산](ci-hosted-budgets.md)을 따른다.

## develop 통합

`develop-subjects`는 전체 이력의 커밋 제목을 검사하고 `develop-lint`는 포맷과
golangci-lint를 검사한다. gopls, race, integration, 플랫폼 조합과 snapshot은 전체 검사에서 실행한다.
`develop-test`는 checkout 시점의 origin/develop이 후보의 조상인지 확인하고 그 SHA를 기록한다.
`tools/affectedtests --develop`은 현재 Linux 빌드의 Go 역의존 관계와 embed 입력을 읽는다.
테스트만 바뀌면 해당 패키지, 문서만 바뀌면 문서 검사, 삭제·이동·공유 도구·미확인 입력이면
전 패키지를 검사한다. 문서 검사는 항상 실행하고 입력 누락이나 빈 선택은 실패한다.
기존 `monitors/MON-<숫자>.md`의 일반 파일 수정은 기준·HEAD·인덱스의 Git 모드와
작업 트리 경로를 확인하고 embed 입력이 아닐 때 문서 검사로 선택한다. 추가·삭제·이동,
심볼릭 링크, 불확실한 모드와 태스크 카드는 전체 검사로 남는다. 선택 결과의 종류와
선택 항목 수는 `affectedtests_selection_v1`로 CI 표준 오류 로그에 남기며 경로는 기록하지 않는다.
원격 통합은 fast-forward만 허용한다. 기준 브랜치가 앞서면 갱신된 후보로 다시 검사한다.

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

develop 규칙은 세 `develop-*` 작업을 모두 요구한다. master의 `require-ci`는 기존
`lint`·`test`·`commit-subjects`를 유지한다. [실제 설정 기록](ci-required-checks.md)을 참고한다.
전체 검사에서 `ci-ok`는 모든 작업의 결과가 success일 때만 성공하며 skip과 취소도 거절한다.

## CE 통합 CI 증거

검증기가 받는 두 SHA만으로는 같은 커밋을 가리키는 master와 develop을 구분할 수 없다.
따라서 경량 검사 결과는 CE 전체 CI 증거로 사용하지 않는다. 작업 브랜치에서 빠르게 통합할 때는
대상의 독립 리뷰 또는 사용자 승인 경로를 쓰며 GitHub 필수 검사도 통과해야 한다.

2026-12-07부터 `.ce/task-runtime.yaml`이 `integration-ci-verifier:
.ce/readiness/ci-evidence`를 선언한다(TASK-655). 기본 정책 `ci-or-review`에서
`ce task run-finish --verification-evidence ID`는 이 검증기가 `ready`/`matched_pass`를
돌려주면 리뷰나 사용자 승인 없이 통합한다. 둘 다 테스트나 CI job을 실행하지 않는다.

- 생성: 동일 SHA의 전체 push CI가 성공한 뒤 `go run ./tools/cievidence run --source-dir W
  --source-sha S --target-sha T`. S에 대한 `ci.yml` push run 중 가장 최근 것과 그 최신
  attempt의 job을 GitHub API로 읽는다. 모든 job이 성공이고 `ci-ok`·`commit-subjects`·`lint`·`test`가
  있을 때만 v3 기록을 만들어 `ce task gate-evidence`로 저장하고 `evidenceId`를 출력한다.
- 검증: CE가 T의 고정 checkout에서 런처를 실행한다. 검증기는 T의
  `.ce/readiness/ci-evidence.json`과 GitHub 재조회로 기대값을 만들고
  `ce validate gate-evidence`가 저장 증거와 대조한다. check의 invocationDigest가 run ID·
  attempt·job ID를 담아, 재실행 등으로 run이 바뀌면 증거를 다시 만들어야 한다.
- 거절: S가 T의 자손이 아닐 때(fast-forward가 아니면 CI가 본 트리와 통합 트리가 다르다),
  실패·진행 중·누락 job, GitHub 응답 오류, 후보가 정책의 `protectedPaths`를 바꿀 때. 목록은
  `.ce/`·`.github/`, lint·release·gz-git·mise 설정, GNU make가 읽는 세 이름(`GNUmakefile`·
  `makefile`·`Makefile`), `go.mod`·`go.sum`·`go.work`·`go.work.sum`, `ci.yml`이 실행하는
  `scripts/` 파일, `ci.yml`과 그 make target이 실행하는 `tools/` 디렉터리(`tools/internal/`,
  검증기 자신 포함)다. 경로는 Unicode 단순 대소문자 접기 뒤에 비교해 대소문자만 다른
  경로도 거절하며, 항목을 `[A-Za-z0-9._/-]`로 제한해 NFC 변형도 함께 막는다. 그런
  단위는 리뷰로 통합한다. 모든 거절은 stderr에 원인을 남긴다.
- 보증 범위: 보호 목록은 검사 정의와 빌드 해석을 지키는 이중 방어일 뿐이다. 게이트
  도구는 제품 패키지(`internal/config` 등)도 가져다 쓰므로, 이 경로가 보증하는 것은
  필수 CI가 바로 그 후보에서 통과했다는 사실뿐이다. 후보가 공유 코드를 통해 검사를
  약화했는지는 독립 리뷰나 사람의 전체 실행이 판단한다(ce-agent-kit
  `docs/10-ce-cli/48-trunk-authorization.md`의 "확대된 후보").
- 한계: ce-agent-kit의 v3 계약은 로컬 runner의 실행 관측을 전제한다. 이 기록은
  GitHub API 관측이라 toolchain 플랫폼을 `github-actions`/`hosted`로 적고, 근거는 검증
  시점의 재조회다. 공개 저장소라 토큰 없이 조회하며 `GH_TOKEN`·`GITHUB_TOKEN`이 있으면
  쓴다(익명 한도 시간당 60회).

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

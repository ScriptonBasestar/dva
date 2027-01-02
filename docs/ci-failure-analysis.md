# GitHub CI 실패 분석

CI가 실패하면 사용하는 에이전트 세션에 실패 run URL과 대상 저장소를 전달해
조사·수정을 맡긴다. 상시 감시 프로세스나 별도 분석 스크립트는 운영하지 않는다.

## 조사 입력

- 실패 run URL 또는 run ID, workflow, branch와 head SHA를 확인한다.
- 실패 job·step 로그, annotation, 진행 artifact를 수집한다.
- 현재 수정하려는 SHA와 실패 SHA가 다르면 그 차이를 먼저 확인한다.
- 로그 blob이 없으면 누락을 명시한다. timeout만으로 CPU 부족·데드락 등을 단정하지 않는다.
- 변경과 직접 관련된 실패를 재현하고, 코드·테스트·의존성·workflow·runner 문제를 구분한다.

GitHub CLI로 최근 실행과 특정 실패 로그를 조회할 수 있다.

```bash
gh run list --workflow ci.yml --limit 5
gh run view <run-id> --log-failed
```

재사용 요청문은 ce-workbook의
`task_management/reference/legacy-manual/09-github-actions-repair.md`에서 관리한다.
Git 작업과 검증은 이 저장소의 `AGENTS.md` 및 [CI 프로필](53-ci-profiles.md)을 따른다.
검사 완화로 통과시키지 않고, 분석 결과와 실제 CI 통과 증거를 구분한다.

## CI 증거 보존

CI는 `master`·`develop`·`ci/full/**` push, 두 브랜치 대상 PR, merge queue, 수동 실행을 지원한다.
[문서와 설정만 바뀐 push](ci-docs-settings-push.md)는 실행하지 않는다.
새 실행이 이전 실행을 취소하는 조건은 [중복과 취소](ci-event-routing.md#중복과-취소)를 따른다. 일반 테스트에는 GitHub의 step/job
deadline과 별도로 GNU `timeout`의 10분 제한과 30초 강제 종료 유예를 적용한다.
테스트 자체의 package별 5분 제한이 끝나도 하위 프로세스나 출력 pipe 때문에
`go test`가 종료되지 않는 경우에 대비해, runner가 살아 있을 때 실패 기록을 보존한다.
일반 테스트의 JSON 진행 기록은 shard별 `test-progress-<shard>-*`, 통합 테스트는
`integration-progress-*` artifact로 14일 보존한다. Bash `pipefail`로 `tee`가
테스트 실패를 성공으로 바꾸지 못하게 한다. runner 자체가 통신을 잃으면 후속 artifact
업로드도 실행되지 않을 수 있다. Linux hosted 통합 검사는 유지하고 macOS는 [명시적 로컬 검증](ci-macos-local.md)으로 수행한다.

## 검증 기록

2026-12-07: 아래 2026-11-04 기록의 후속으로 `integration-ci-verifier`를 선언했다(TASK-655).
hosted CI 성공을 CE 통합 증거로 쓰는 방법은 [CE 통합 CI 증거](ci-integration-evidence.md)에 있다.

2026-11-17: 선택기·fake port·reseal·측정 환경 보정과 남은 성능 관찰은
[CI 트러블슈팅 기록](ci-troubleshooting.md)에 정리했다.
수치와 원문은 기존 실측 문서를 참조한다. [수집안 분석](ci-metrics-proposal.md)과
TASK-619의 [현재 실행 메트릭](ci-metrics.md)은 제안·구현 상태를 구분한다.

2026-11-05: TASK-575의 고정 후보 `7da534ae`에서 native full 실행
`6718eaa06559cf7162e74707a7370e73`의 `TestFailFastFalseProfileDeadlineStopsRunningStep`가
시작 marker 부재로 실패했다. guarded race 단독 10회에서도 8회 재현됐다.
profile deadline은 잠금·증거 기록 등 셸 시작 전 준비 시간도 포함하므로 40ms 안에
셸이 시작된다는 테스트 가정이 잘못됐다. 제품 timeout은 변경하지 않고 fixture에 2초의
profile 준비·실행 예산과 30초의 작업을 설정한다. marker 및 run/step `timed_out` 검사를
유지하고 5초 내 반환도 확인해, 시작하지 않은 작업이나 자연 종료를 성공으로 세지 않는다.
이는 별도 doctor 부하 플레이크의 해결 증거가 아니다. 수정 후 결과는 delivery의 새 CI
실행으로 판정하며 이 실패 실행은 보존한다.

2026-11-04: DVA는 `.ce/task-runtime.yaml`에 보드 판정 runner만 선언하며,
`integration-ci-verifier`는 선언하지 않는다. 따라서 hosted CI 성공을 CE 통합의 CI 증거로
직접 수용하는 경로는 아직 없고, 현재 자동 통합은 독립 리뷰 증거를 사용한다.
`tools/cilabels`는 Makefile–workflow 타깃, `tools/ciparity`는 docs 단계 도구의 정합성을
검사하며 통합 CI 증거 검증기를 대신하지 않는다. 후속 도입 시에는 이 검사들과 필요한
hosted job 집합을 대조해야 한다. 공통 증거 형식과 검증은 catalog ID `ce-agent-kit`의
`docs/10-ce-cli/48-trunk-authorization.md`가 소유한다.

2026-11-04: `TestRunDoctorCommandTimeoutTerminatesShellChildren`의 보고된 부하
플레이크는 guarded 단독 테스트 20회에서 재현되지 않았다(패키지 합계 4.529초).
현재 테스트는 PID 파일 미생성을 `read child pid`, 종료되지 않은 자식을
`timed out command left child pid … running`으로 구분한다. 보고된 실패의 원시 로그가
없어 시작 지연과 자식 종료 실패 중 어느 쪽인지 확정하지 않았으며, timeout이나
성공 기준을 완화하지 않았다.

2026-11-04: `75a6efb6`에서 `sh scripts/without-dva.sh go test -count=1 ./...`는
모든 Go 패키지가 통과한 뒤 exit 97로 종료됐다. 설치 테스트가 상속한 PATH를
`install-binary`의 경고 검사에 전달하면서 가드의 `dva version`을 실행한 것이 원인이다.
설치 테스트의 PATH는 필요한 도구만 연결한 임시 디렉터리로 격리하고, DVA shadow와
실패 도구는 각 테스트의 fixture로 제공한다. 실제 설치기의 경고와 복구 가드는 유지한다.
수정 커밋 `beb87b4a`는 로컬 `make recovery-check`와
[hosted CI 전체 검사](https://github.com/ScriptonBasestar/dva/actions/runs/41779551516)를
통과했다. `master` 통합 뒤 실행은 별도 결과로 확인한다.

2026-10-14: 후보 `6c37f680`의 개별 test job 재실행은 지원되지 않았고,
실패 job 범위 요청은 현재 인증으로 거부됐다. 요청 전후 attempt 1·동일 source·
cancelled 상태를 확인했다. [후속 증거](hosted-candidate-followup.json)와
ISSUE-515에 기록했으며,
새 실행 성공이나 취소 원인 해결을 뜻하지 않는다.

2026-10-07: Mac의 `make recovery-check`와 통합 검사가 통과했다.
Go 1.26.5 Debian 12 Linux ARM64에서 단일 CPU의 전체 race/coverage 검사도
34개 패키지가 통과했다. GitHub Ubuntu AMD64 환경의 통과를 대신하는 결과는 아니다.
커밋 `43baa01e`의 Linux 통과 기록은 집계 오류였다. 당시 이미지에 `column`이 없어
Make help 검사 하나가 실패했고, 해당 도구를 설치한 새 컨테이너에서 재검증했다.

## 로컬 Go 테스트 하나를 수정 후 확인할 때

DVA 자체 CI에서 출력한 `ci-metrics: measurement=…`의 ID로
`dva ci retry-failed <measurement-id>`를 호출한다. CI 실행 ID와 측정 ID는 서로 다르다.
개발 호스트의 에이전트 훅에서는 등록된 DVA의 절대 경로를 사용한다.

원래 실패를 수집할 때 패키지와 테스트 이름을 확인할 수 있었고 로컬 전용 기록이
남은 경우에만 사용할 수 있다. 기존 익명 로그에서 테스트 이름을 추정하거나 전체
패키지를 대체 실행하지 않는다. 수정 후보에서 얻은 결과는 실패 원인 확인용이다.
병합·배포 여부는 해당 단계가 요구하는 CI 결과로 판단한다.

## WaitDelay expired로 실패한 단계

`exec: WaitDelay expired before I/O complete`는 단계의 명령이 0으로 끝난 뒤에도 출력 파이프가
1초 안에 닫히지 않았다는 뜻이다. 명령이 남긴 하위 프로세스가 stdout이나 stderr를 계속 잡고 있는지 확인한다.

느리거나 멈춘 콘솔은 원인이 아니다. 실행은 콘솔을 기다리지 않고, `dva ci`는 실행 결과가 정해진 뒤에만
남은 출력을 콘솔에 마저 쓴다. 콘솔 쓰기가 오류를 반환하면 실행 상태는 그대로 두고 `dva ci`만 0이 아닌 코드로 끝난다.
`dva ci full | head`처럼 읽는 쪽이 파이프를 닫아도 같다. 실행은 끝까지 진행해 결과를 기록하고, `dva ci`는
콘솔에 쓰지 못했다고 stderr에 알린 뒤 0이 아닌 코드로 끝난다.
`dva ci queue drain`은 stderr가 닫히면 종료 코드를 유지하고 오류를 결과 문서의 `detail`에 남긴다.
전체 출력은 `dva ci logs <run-id>`로 확인한다. 로그가 256 MiB를 넘거나 심볼릭 링크처럼 일반 파일이 아니면
읽지 않고 오류로 끝난다.

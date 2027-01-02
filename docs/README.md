# 설계 문서 색인

`docs/`의 읽는 순서를 안내한다. 내용의 정본은 각 문서이며 이 파일은 분류만 소유한다.
번호는 파일 식별자일 뿐 순서나 주제 대역을 뜻하지 않는다 (`decisions/502-*`).

## 설정과 실행 모델

1. [선언형 stack과 plans](40-declarative-stack-and-plans.md)
2. [실행 계획과 CLI](41-execution-plans-and-cli.md)
3. [실행 계획 해석](31-execution-plan-resolution.md)
4. [설정 병합 규칙](30-config-merge-semantics.md), [예시](30-config-merge-examples.md)
5. [설정 모듈](32-config-modules.md)
6. [마이그레이션과 호환성](42-migration-and-compatibility.md)
7. [명령 표면 재구성](43-command-surface-restructure.md)

## 기능 설계

- [선택형 CI 실행기 등록과 결과 조회](490-executor-interface.md)
- [plans alias/extends](55-plan-alias-extends-design.md)
- [validate 억제 수단](56-suppression-ergonomics-design.md)
- [devbox native-lifecycle](57-devbox-native-lifecycle-guide.md)
- [init native 선언 탐지](63-init-native-declaration-discovery.md)
- [interaction 훅의 plan 스코프](64-plan-scoped-interaction-hooks.md)
- [원격 산출물 작업](62-remote-artifact-jobs.md)
- [원격 리소스 접근 터널](68-remote-access-tunnel.md)
- [kubernetes Secret 목적지](69-kubernetes-secret-target.md)
- 비교안 동시 실행: [설계](75-variant-comparison-design.md),
  [config 모드 규칙·결정 기록](75-variant-comparison-details.md)
- 이슈 트래커 연동: [설계](76-issue-tracker-design.md),
  [설정과 dedupe](76-issue-tracker-config.md), [어댑터와 command 프로토콜](76-issue-tracker-adapters.md),
  [텍스트 처리 계약](76-issue-tracker-redaction.md), [필드 형식과 근거](76-issue-tracker-fields.md),
  [비밀 이름 규칙](76-issue-tracker-secret-names.md)
- Capability-driven init: [설계](58-capability-driven-init-design.md),
  [검증](59-capability-driven-init-verification.md),
  [인벤토리](60-capability-driven-init-label-inventory.md),
  [거버넌스](61-capability-driven-init-census-governance.md)

## CI와 증거

- [CI 검사 프로필과 전달 절차](ci-workflow.md)
- [CI 프로필](53-ci-profiles.md)
- [표준 CI 계약의 DVA 구현](ci-standard.md)
- [native 단계의 조건부 선택](ci-step-conditions.md)
- [기록된 단계 시간 순위](ci-history-recorded-ranking.md)
- [CI 이벤트별 검사 계약](ci-lifecycle.md), [채택 계획과 현재 적용 상태](ci-lifecycle-adoption.md)
- [원격 CI 이벤트와 입력](ci-event-routing.md), [문서와 설정만 바뀐 push](ci-docs-settings-push.md), [CE 통합 CI 증거](ci-integration-evidence.md), [필수 검사 ruleset 관찰](ci-required-checks.md), [Hosted CI 실행 예산](ci-hosted-budgets.md), [로컬 macOS 검증](ci-macos-local.md)
- [DVA 자체 commit 검사 파일럿](ci-commit-pilot.md), [제한된 실측](ci-commit-measurements.md)
- [테스트 격리·선택기 개선 후 실측](ci-commit-followup-measurements.md)
- [일반 Go 변경·full lint 실측과 재사용 판정](ci-production-measurements.md)
- [CI 결과 재사용과 전체 재실행](75-ci-result-reuse.md)
- [CI 증거 조회와 worktree 간 재사용](ci-reuse-lookup.md)
- [subproject 범위 CI](71-ci-subproject-scope.md)
- [CI receipt attestation](72-ci-receipt-attestation.md)
- [유한 OCI 단계](ci-oci-steps.md)
- [native child CI 구성](ci-child-composition-proposal.md), [검증 기록](ci-child-composition-evidence.md)
- [CI 실패 분석](ci-failure-analysis.md), [reseal 오류 분류 결함](reseal-error-classification.md)
- [CI 트러블슈팅 기록](ci-troubleshooting.md), [실행 메트릭 수집](ci-metrics.md), [수집안 분석](ci-metrics-proposal.md)
- [CI 실행 관측](ci-execution-observability.md), [Grafana로 CI 메트릭 보내기](ci-metrics-export.md)
- [Native CI stage observations](ci-native-stages.md)
- [로컬 자원 입장](ci-resource-admission.md)
- [CI 대기열 (`dva ci --queue --wait`)](ci-queue.md), [비동기 CI 요청](ci-queue-requests.md),
  [실행 창과 창 질의](ci-queue-schedule.md), [비동기 CI 요청 drain](ci-queue-drain.md),
  [drain의 창 경계와 결과 대응](ci-queue-drain-outcomes.md),
  [통합 브랜치 단위 대체](ci-queue-target.md)
- [Env 경고 후속 항목 재현](env-warning-reproduction.md)
- [선택적 완료 근거](evidence-capture.md)

## 운영 절차와 에이전트 규칙

- [수동 공개 릴리스](52-manual-release-runbook.md)
- [버전 기준](versions.md)
- [improve flow 백업과 복원](50-improve-flow-backup-and-restore.md)
- [flowcheck 규칙](51-flowcheck-rules.md)
- [프로젝트 개발도구 위임 진단 기록](74-project-local-tooling-verification.md)
- [agent deny 규칙 (생성물)](agent-deny-rules.md)
- [봉인 카드 정정](406-sealed-card-correction.md), [카드 이름 변경](407-correction-procedure.md)
- [`ce task gate` 연결 지점](65-ce-task-gate-attachment-options.md)

## 역사 기록

- [Command Surface 실행 런북](53-command-surface-agent-execution.md),
  [Renewal 런북](54-command-surface-renewal-agent-execution.md)
- [생성물 크기 규칙 인계](70-generated-artifact-upstream-report.md)
- [Rust worker 로컬 설치 기록](local-rust-worker-installation.md)

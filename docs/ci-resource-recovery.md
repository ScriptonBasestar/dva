# 운영자 자원 claim 복구

[로컬 자원 입장](ci-resource-admission.md)의 격리된 claim 한 건을 대상으로 한다.
`not-held`는 감독자 lease 락이 없다는 뜻이며 작업·자손의 종료 증명이 아니다.
복구는 프로세스를 종료하거나 기존 CI의 `running`·실패·미완료 결과를 바꾸지 않는다.

## 자동 판정과 목록

claim은 감독자 PID, boot ID, 시작한 프로세스 그룹, 기록 전 launch 수를 남긴다.
재부팅이 확인되거나 감독자와 기록된 그룹이 모두 사라졌으면 입장(admission)이 해당
claim을 스스로 해제하고 DVA가 작성한 근거를 영수증에 남긴다. 격리 claim만 입장을 막으면
제한 시간을 기다리지 않고 claim ID와 함께 즉시 실패한다.

`dva resource recover`를 flag 없이 실행하면 격리 claim마다 판정(`liveness`)과
다음 조치(`next`)를 출력한다. 목록 조회는 `resource status`와 같이 기록된
`worker_limits`만 달라졌다고 검증할 수 있는 정책도 허용한다. 격리된 작업이 이런
정책으로 시작됐다면 `required_policy_fingerprint`에 원래 정책의 지문을 표시한다.
이때는 해당 지문과 일치하는 정책 파일을 `--policy`로 지정해 목록을 다시 확인한다.
복구 계획과 해제에는 원래 정책과 정확하게 일치하는 지문이 필요하다.

`--claim-id`만 주면 digest와 fingerprint를 DVA가 직접
계산한다. 종료가 증명된 claim은 `--apply`만으로 해제된다. 증거 필드가 없는 기존 claim,
launch 기록 전에 감독자가 죽은 claim(`needs_operator`)은 사람이 터미널에서 claim ID를
입력해야 한다. 작업이 아직 남아 있으면 거부한다. 아래 근거 파일 경로는 이 자동 판정을
쓰지 않을 때만 필요하며, 근거 파일이 있어도 종료가 증명되지 않은 claim은 터미널 확인을 거친다.

## 공통 결속과 실행

근거는 현재 사용자 소유 0600 일반 JSON 파일로 준비한다. 절대 경로, 정확한 claim ID,
원본 claim 바이트의 SHA-256, 정책 fingerprint를 결속한다. fingerprint는 원본의
`Policy` 값이며 현재 정책을 정규화해 재검증한다. 정책 파일 자체의 바이트 hash와 다르다.

```text
dva resource recover --policy <절대-정책-경로> --claim-id <ID>
  --claim-sha256 <SHA256> --policy-fingerprint <FINGERPRINT>
  --evidence-file <절대-근거-파일-경로>
```

명령은 한 줄로 실행한다. 기본값은 읽기 전용 계획이며 성공해도 실제 해제를 뜻하지 않는다.
`--apply`가 실제 적용을 선택한다. 전역 `--dry-run`은 `--apply`보다 우선한다.
적용은 운영자 터미널에서 확인하며 에이전트가 이 확인을 대신 입력하지 않는다.

## 기본 경로: 종료 확인

workload 소유자가 작업과 자손의 종료를 확인한 경우다. 에이전트는 이를 추정하거나
종료 확인 근거를 대신 작성하지 않는다. 기존 근거 형식과 확인 문구를 유지한다.

```json
{
  "claim_id": "<32자리 소문자 hex>",
  "claim_sha256": "<원본 claim SHA-256>",
  "policy_fingerprint": "<정책 fingerprint>",
  "workload_ended": true,
  "explanation": "<소유자와 작업·자손 종료를 확인한 근거>"
}
```

운영자는 확인 시 claim ID를 그대로 입력한다.

## 별도 경로: 종료 여부 미확인 위험 수용

프로세스 식별·종료 증거가 없는 기존 claim의 작업 종료를 증명할 수 없을 때, 운영자가
**기존 작업과 새 작업이 겹칠 위험을 명시적으로 수용**하는 자원 회계 결정이다.
`--accept-unknown-workload`와 아래 별도 근거를 함께 사용한다. 자동 만료·자동 회수가 아니다.

```json
{
  "claim_id": "<32자리 소문자 hex>",
  "claim_sha256": "<원본 claim SHA-256>",
  "policy_fingerprint": "<정책 fingerprint>",
  "workload_state": "unknown",
  "decision": "release-accounting",
  "accept_overlapping_workload": true,
  "authorization_ref": "<위험 수용에 대한 사용자 승인 원문 참조>",
  "reason": "<미확인 상태에서 점유를 반환하는 구체적인 이유>"
}
```

`authorization_ref`는 근거의 참조이며 DVA가 대화 시스템의 신원을 독립 인증한다는 뜻이
아니다. 운영자가 터미널에서 `RELEASE UNKNOWN <claim-id>`를 정확히 입력해야 한다.
종료 확인 필드와 이 형식을 섞거나 flag 없이 미확인 근거를 사용하면 거부한다.
종료 상태 미확인을 종료 확인으로 바꾸지 않으며, 결과의 `workload_state`도 `unknown`이다.
`accounting_released`는 자원 회계 반영 여부이며 작업 종료나 검사 성공을 뜻하지 않는다.

## drain이 남긴 작업 트리

[`dva ci queue drain`](ci-queue-drain.md)은 지워도 되는지 증명하지 못한 작업 트리를 지우지 않고
멈춤 문서의 `retained`에 (경로, 이유)로 남긴 뒤 `worktree_retained`(3)로 멈춘다. 그 경로의 요청은
`pending` 그대로이며 `dva ci queue list`가 마지막 이유 `worktree_retained`를 보이고, `dva ci queue
show`가 그 시도의 `detail`에 남긴 까닭을 보인다. 남기는 경우는
짝 파일(`HostRoot()/drain/worktrees/<h>.claim`)의 claim이 아직 끝나지 않았거나(quarantine 포함),
claim이 `workload_state` `unknown`으로 복구됐거나, 복구 영수증을 읽지 못했거나(근거 객체가 없는
영수증 포함), git이 트리를 지우지 못한 경우다.

1. `dva ci queue drain --dry-run --json`으로 `retained`의 경로와 이유를 확인한다. 다른 drain이
   돌고 있으면 `already_running`이므로 끝나기를 기다린다.
2. 이유가 claim이면 위 절차로 그 claim을 먼저 복구한다. 그 트리에 쓸 수 있는 프로세스가 남아
   있지 않음을 workload 소유자가 확인해야 한다. 에이전트는 이를 추정하지 않는다.
3. 남은 프로세스가 없음을 확인한 뒤 운영자가 터미널에서 그 경로를 지운다. 트리가 저장소의
   작업 트리로 등록돼 있으면 `git -C <공통 디렉터리> worktree remove --force <경로>`, 등록이 없으면
   그 경로만 지운 뒤 `git -C <공통 디렉터리> worktree prune`을 실행한다. 같은 이름의 `<h>.claim`
   짝 파일도 지운다. 다른 이름의 항목은 건드리지 않는다.
4. 다음 drain이 그 요청을 다시 후보로 본다.

`join_check_error`(3)는 동기 결과를 받는 판정이 오류를 낸 경우다. 요청은 `pending`, 시도 횟수는
그대로이며, 후보가 요청 순서라 같은 오류가 대기열 전체를 막는다. 입력을 다시 재다 난 일시
오류면 다음 drain에서 풀린다. `detail`이 flight 기록이나 영수증을 읽지 못했다고 하면 운영자가 그
영수증(`<상태 디렉터리>/<ID>.json`, 기본 상태 디렉터리는 `HostRoot()/ci`)을 확인하고, 깨진
영수증을 가리키는 flight 잠금 파일(`<상태 디렉터리>/locks/flight-<요청 열쇠의 sha256>.lock`)을
고친다. 동기 `--queue --wait`나 drain이 돌지 않을 때만 고친다.

## 보존·실패·후속 검사

두 경로 모두 전역 상태 락과 대상 lease 락 안에서 원본·정책·근거를 다시 검증한다.
보유 중인 lease, 대기 claim, 바뀐 digest, 잘못된 파일을 거부하며 다른 claim은 처리하지
않는다. 원본과 근거를 비공개 `.recovery-receipt`에 보존·동기화한 뒤 원본 claim을 같은
디렉터리의 `.released` 파일로 원자적으로 옮긴다. lease 락 파일은 보존한다.

영수증 파일만으로 용량 반환 완료를 판정하지 않는다. 실패 시 결과와 보존 파일을 확인하고
반복 적용하거나 파일을 삭제하지 않는다. 적용 후 `resource status`로 남은 claim을 확인한다.
미확인 경로의 중첩 실행 위험은 복구 뒤에도 남는다. 이후 CI는 자체 게이트와 실행 승인
조건을 충족해야 하며 기존 실패 기록 삭제나 검사 성공 조작을 허용하지 않는다.

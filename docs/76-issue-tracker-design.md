# 이슈 트래커 연동 설계

상태: **채택(2026-12-07)**. 설정·검증·`preview`·`check`·`status`·`--report`와 모든 어댑터를 구현했다. 실행 카드와 순서는 [ROADMAP.md](../ROADMAP.md)가 소유한다.
설정 계약은 [설정과 dedupe](76-issue-tracker-config.md), 어댑터 계약은
[어댑터와 command 프로토콜](76-issue-tracker-adapters.md), redaction은
[텍스트 처리 계약](76-issue-tracker-redaction.md)([필드 형식](76-issue-tracker-fields.md),
[비밀 이름](76-issue-tracker-secret-names.md))이 소유한다. 지원 표시는
검증 뒤 [USAGE.md](../USAGE.md)에만 한다.

## 문제

`dva ci` 프로필이 실패하거나 `dva validate`·`dva doctor`가 문제를 보고해도 결과는 실행한
머신의 receipt와 터미널에만 남는다. 같은 실패가 여러 runner·개발자에게서 반복되면 사람이
매번 손으로 이슈를 찾고 만들며, 이미 열린 이슈인지 머신 사이에서 알 방법이 없다.

## 채택 기준 대조

[기능 채택 기준](../SOUL.md#기능을-채택하는-기준) 네 질문에 대한 답이다.

1. 선언된 검사의 실패를 같은 사실로 한 번만 추적하지 못하는 결과 전달 문제를 해결한다.
2. 기존 `ci.profiles`·validate·doctor 결과를 입력으로 쓰고 새 실행 경로를 만들지 않는다.
3. 보낼 내용을 `preview`로 먼저 보여 주고, 전송 결과(생성·갱신·오류)를 receipt와 출력에 남긴다.
4. 이슈의 수명 주기(배정·종료·우선순위)는 트래커와 사람이 소유한다. DVA는 결과를 전달하고
   상태를 읽을 뿐 이슈를 닫지 않는다. [제품 경계](../PRODUCT.md#product-boundaries)의
   "결과 전달" 책임 안에 둔다.

## 결정

| 결정 | 근거 기준 |
|---|---|
| DVA는 특정 트래커·CE에 의존하지 않는다. 내장 어댑터는 공개 REST 표준만 쓰고, 나머지는 `command` 어댑터로 설정만으로 연결한다. OAuth 브라우저 흐름·SSO 직접 연동 없이 조직이 발급한 토큰을 쓴다 | 사용자 결정, 의존 방향(ARCHITECTURE) |
| 전송은 두 열쇠: dva.yml의 이벤트 활성화와 호출의 `--report`가 모두 있어야 한다 | 바깥으로 나가는 효과는 호출에서 보여야 한다(SOUL 5). 편집 루프 실패가 이슈가 되지 않는다 |
| dedupe 상태는 트래커 자체가 소유한다. 이슈 본문의 marker와 정확 일치 label로 찾는다 | 머신 간 일관성, 로컬 상태 동기화 불필요 |
| 트래커 오류는 CI·validate·doctor 판정과 종료 코드를 바꾸지 않는다 | 실패를 성공으로, 성공을 실패로 바꾸지 않는다(SOUL 4) |
| 바깥으로는 허용 필드만 보낸다. 메시지·로그 발췌는 별도 opt-in(기본 끔)이며 남은 비밀값이 검출되면 통째로 뺀다 | "로그는 자동 게시하지 않는다"([CI 프로필](53-ci-profiles.md#결과와-소유권)). 인코딩 열거로는 비밀값 부재를 보장할 수 없다 |
| 비밀값은 환경 변수 이름만 dva.yml에 둔다. 값 필드는 스키마에 없다 | 평문 비밀값 금지(SOUL 3) |
| DVA는 이슈를 닫지 않는다. 닫힌 이슈의 재발은 기본 새 이슈다 | 닫음은 사람의 판단이며 소유를 중복하지 않는다 |

## 사용 흐름

1. **CI 실패 → 이슈**: `dva ci full --report`가 끝나면 실패한 단계마다 fingerprint를 만들고
   트래커에서 찾는다. 열린 이슈가 있으면 댓글, 없으면 생성한다. 판정은 이미 기록된 뒤다.
2. **validate·doctor 문제 → 이슈**: `dva validate --report`, `dva doctor --report`가 같은
   dedupe 모델로 문제 하나당 이슈 하나를 관리한다.
3. **상태 읽기**: `dva tracker status`와 `dva ci status --with-tracker`가 연결된 이슈의
   id·url·open/closed를 보여 준다.

## CLI 표면

```bash
dva tracker check                     # 설정·자격 증명·연결 확인, 쓰기 없음
dva tracker preview ci <run-id>       # 기록된 실패 receipt로 보낼 내용 출력, 네트워크 없음
dva tracker preview validate|doctor   # 현재 결과로 보낼 내용 출력
dva tracker status [--run <id> | --fingerprint <fp>] [--json]
dva ci full --report                  # 실패 시 전송
dva ci full --report=preview          # 전송 없이 보낼 내용과 찾을 fingerprint 출력
dva validate --report[=preview]
dva doctor --report[=preview]
dva ci status --with-tracker          # receipt에 연결된 이슈 상태를 함께 조회
```

`tracker`는 예약 명령 이름이 된다(`target`·`compare`와 같은 규칙). `--report`는 이벤트가
비활성이면 "event disabled in dva.yml", 실행한 프로필이 `events.ci_failure.profiles`에 없으면
"profile not listed in tracker events"로 알리고 아무것도 보내지 않는다. 이때도 종료 코드는
원래 명령의 판정이다. `--step` 실행은 원래 프로필로 센다.
`preview` 출력은 실제 전송과 같은 redaction·크기 제한을 거친 결과다.
`--report`는 전송 전에 `check`를 한 번 실행한다(command 어댑터의 `find_consistency` 선언이
필요하다). `check`가 실패하면 아무것도 보내지 않고 `error`로 보고하며, 경고는 출력에만 남긴다.

`dva ci status`는 원래 현재 설정·비밀값을 읽지 않는다. `--with-tracker`를 줄 때만 receipt의
`Root`(현재 checkout·서브프로젝트·`--root`만)에 있는 **현재** 설정에서 소유 규칙([병합과 소유](76-issue-tracker-config.md#병합과-소유))으로
`tracker` 블록을 고르고 토큰 변수를 읽는다. 블록이 없으면 경고 한 줄만 낸다. 기본 출력은
receipt의 마지막 전송 결과뿐이다.

## 실패 의미론

- 전송은 판정과 receipt 저장, CI 락 해제 뒤에 실행한다. 프로필 `timeout`에 포함하지 않는다.
- 각 작업은 timeout(기본 15초)을 가지며 한 실행의 전송 전체는 60초를 넘지 않는다.
- 결과는 항목마다 `created`·`commented`·`reopened`·`unchanged`·`preview`·`skipped: limit`·
  `error` 중 하나다. receipt의 선택적 `tracker` 필드와 stderr 요약(`tracker: error: <kind>: <message>`)에 남는다.
- `error`는 숨기지 않는다. 텍스트 출력은 경고 줄, `--json`은 `tracker.errors[]`에 싣는다.
  판정 명령(`ci`·`validate`·`doctor`·`ci status --with-tracker`)의 종료 코드는 바꾸지 않는다.
  트래커 응답 자체가 결과인 `dva tracker check`·`dva tracker status`만 설정 없음·인증·조회
  오류에 0이 아닌 코드를 낸다.
- 전송 대상이 `limits.max_items_per_run`을 넘으면 넘은 항목을 `skipped: limit`로 보고한다.
- busy(락 충돌)·조건 생략·fail-fast로 취소된 단계는 실패가 아니므로 보내지 않는다.

## 보안과 개인정보

- **텍스트 처리 계약**: [텍스트 처리 계약](76-issue-tracker-redaction.md)의 I1~I4를 지킨다.
  바깥으로는 허용 필드만 나가고 자유 텍스트는 fail closed 발췌로만 나간다. 알려진 경로는 발췌·
  signature에서 placeholder가 되며, 가림이 경로 치환보다 우선한다. 인코딩 변형·패턴 가림과 남은
  비밀값 검사는 심층 방어이며 범위는 TASK-647의 corpus와 property·fuzz 테스트가 검증한다.
- **오프라인 preview의 한계**: `dva tracker preview ci <run-id>`는 receipt와 로그만 읽고 값
  목록은 preview 시점의 현재 설정·환경에서 다시 만든다. 원래 실행에만 있던 값은 알 수 없으므로
  출력 첫 줄에 "redaction uses current values"를 표시한다. 실제 전송은 실행 자신의 값을 쓴다.
- **경로·호스트**: [I2](76-issue-tracker-redaction.md#불변식)를 따른다. 경로 요소 경계에서 끝나는
  **알려진** 경로만 placeholder나 root 상대 경로가 된다. 검사가 디코딩하는 형태로 남은 알려진 경로나
  사용자 이름은 발췌를 통째로 뺀다. 그 밖의 절대 경로와 인코딩은 best-effort다. 호스트 이름 필드는 없다.
- **로그 발췌**: CI 로그는 실행당 한 파일이며 단계가 병렬로 섞여 쓰인다. 발췌는 실행 로그의
  마지막 N줄이고 본문에 "run log tail (all steps)"로 표시한다. 로그 전체를 가린 뒤 자르고 검사에
  걸리면 통째로 빼며([발췌](76-issue-tracker-redaction.md#발췌)), 정규화하지 않아 줄 번호가
  남는다. 단계별 발췌는 단계 분리 로그가 생기기 전에는 제공하지 않는다.
- **크기**: 제목 120자, 본문 32 KiB, 로그 발췌 최대 200줄·16 KiB. 넘으면 잘랐다고 표시한다.
- **비밀값 미출력**: 토큰은 preview·오류·로그·receipt에 쓰지 않는다. 트래커 오류 응답 본문도
  redaction 후 512바이트까지만 보여 준다.
- **전송 대상**: 설정한 `base_url` 또는 command 프로세스만 호출한다. 텔레메트리는 없다.
  `https`가 기본이며 loopback 밖의 `http`는 `insecure_http: true`가 있어야 한다. 내장 어댑터는
  시스템 신뢰 저장소와 `ca_file`, 표준 `HTTPS_PROXY`·`NO_PROXY`를 쓴다. 토큰은 `Authorization`
  헤더에만 넣고 URL·로그에 쓰지 않는다.

## 롤아웃

| 순서 | 단계 | 내용 |
|---|---|---|
| a | 설정·검증·preview | `tracker` 스키마, 검증, fingerprint·marker·redaction·본문 렌더링, `dva tracker preview` |
| b | 어댑터 인터페이스·command | 어댑터 계약, dedupe 엔진, `command` 어댑터, `dva tracker check` |
| c | GitHub·GitLab 내장 | 두 REST 어댑터, Enterprise Server·self-managed `base_url` |
| d | CI 실패 보고 | `dva ci --report`, receipt `tracker` 필드, 판정 불변 |
| e | validate·doctor 보고 | `--report`, 문제 단위 fingerprint |
| f | 상태 읽기 | `dva tracker status`, `dva ci status --with-tracker` |
| g | Jira 내장 | Cloud·Data Center REST, JQL label 조회 |
| h | command 예시 | CE·bd 설정 예시, 설치된 도구로 검증 |

a→b가 선행이다. c·d·e·g·h는 b 뒤에 서로 독립적이고, f는 d가 receipt에 남긴 `tracker` 필드를
읽으므로 d 뒤다. d는 c 없이도 `command`로 끝까지 검증할 수 있다.

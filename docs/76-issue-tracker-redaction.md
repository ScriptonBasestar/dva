# 이슈 트래커 연동: 텍스트 처리 계약

상태: **채택(2026-12-07), 미구현**. 전체 설계는 [이슈 트래커 연동 설계](76-issue-tracker-design.md),
fingerprint와 정규화는 [설정과 dedupe](76-issue-tracker-config.md#fingerprint)가 소유한다.

## 범위

호스트 밖(트래커 API 요청, command 어댑터의 argv·stdin)으로 나가는 내용은 이 문서의
[허용 필드](#허용-필드)와 [발췌](#발췌)뿐이다. 이 문서가 두 목록의 정본이다. 단계 `error`,
validate 메시지, doctor finding, 로그 줄 같은 자유 텍스트는 허용 필드가 아니다. 자유 텍스트는
fingerprint의 signature 입력으로 쓰지만 해시만 나가고, 원문은 발췌로만 나간다.

토큰 분리 같은 세부 알고리즘은 계약이 아니며, TASK-647 카드의 적대적 테스트 corpus와 property·fuzz
테스트가 정하고 그 구현 리뷰가 확인한다. corpus에 없는 입력에서 불변식이 깨지거나 심층 방어가
놓친 값을 찾으면 corpus에 사례를 더하고 구현을 고친다.

## 허용 필드

| 필드 | 값 | 쓰는 곳 |
|---|---|---|
| `project_key`, `fingerprint`, `label`(`dva-fp-…`), marker 줄 | 식별 필드 | 모든 요청에 항상 채운다 |
| `source`, `scope`, `subject` | [fingerprint 표](76-issue-tracker-config.md#fingerprint)의 값: 프로필·subproject, 단계 이름·`(profile)`, validate `category`, doctor 검사 `name` | 제목·본문 |
| `status`, 종료 코드 | source별 열거값: `ci`는 단계 `status`, `validate`는 심각도 `error`·`warning`, `doctor`는 검사 결과 `failed`. 종료 코드는 `ci`만, 정수 | 제목·본문 |
| commit SHA·dirty | attestation이 있을 때만, 16진수·bool | 본문·댓글 |
| run ID, CI 실행 URL | run ID, 외부 CI가 표준 변수로 준 실행 URL(GitHub `…/actions/runs/<id>`, GitLab `CI_JOB_URL`) | 본문·댓글 |
| 발생 시각, DVA 버전 | RFC 3339, 빌드 버전 | 본문·댓글 |
| labels | `tracker.labels`·이벤트 `labels`(검증된 label 규칙) | 생성 |
| 프로토콜 필드 | `protocol`, `operation`, `id`, `idempotency_key`, 이전 항목 `url` | 요청 |

각 값은 렌더링 전에 형식(열거값·정수·16진수·URL·검증된 이름)을 확인하고, 맞지 않으면 보내지 않고
비워 둔다. 제목·본문·댓글은 이 필드와 발췌로만 만든다. 키나 줄을 더하려면 이 표를 먼저 고친다.

## 발췌

자유 텍스트는 아래 두 발췌로만 나가며 둘 다 기본으로 보내지 않는다. 켜는 설정은
[선언](76-issue-tracker-config.md#선언)의 `include_message`와 `log_excerpt.max_lines`다.

- **메시지 발췌**: 단계 `error`·validate 메시지·doctor finding의 첫 줄(512바이트).
- **로그 발췌**: CI 실행 로그의 마지막 N줄(설계 문서 "로그 발췌").

발췌마다 순서는 redaction(전체 텍스트에 [심층 방어](#심층-방어) 가림과 I2·I3) → 자르기·크기
제한 → 남은 비밀값 검사다. 자르기 전에 가리므로 자른 경계가 비밀값 가운데에 떨어져도 조각이
드러나지 않는다. 검사가 8바이트 이상인 알려진 비밀값(여러 줄 값이면 8바이트 이상인 줄)이나
알려진 경로·사용자 이름을 하나라도 찾으면 그 발췌 전체를 빼고 그 자리에 `excerpt withheld`만
남긴다. 문제 줄만 빼거나 일부만 보내지 않는다. 검사가 끝나지 못해도 같다.

## 입력 목록

**알려진 비밀값**은 다음 값이다.

- `token_env`·`command.secret_env` 값.
- sops로 복호화한 env 입력 값 전부. DVA는 sops 파일 안에서 비밀인 값과 아닌 값을 구분하지
  않는다.
- 이름이 `*TOKEN*`·`*SECRET*`·`*PASSWORD*`·`*KEY*`인 변수 값. 이름 규칙은 DVA 프로세스 환경과
  DVA가 단계에 넘기는 해석된 env 입력(`env_file`·sops·`env` 선언) 양쪽의 변수에 적용한다.

일반 `env_file` 값(`DEBUG=1`, `APP_NAME=…`)은 대상이 아니다. 여러 줄 값은 줄마다 다룬다.

8바이트 미만 값(여러 줄 값이면 8바이트 미만 줄, 인코딩 변형이면 8바이트 미만 변형)은 가리지도
검사하지도 않고 `check`·preview가 "secret shorter than 8 bytes is not masked"로 경고한다.

**알려진 경로**는 설정 root, `GOMODCACHE`, `GOPATH`, 임시 디렉터리(`TMPDIR`·`os.TempDir()`),
홈 디렉터리(`os.UserHomeDir()`, Windows `USERPROFILE` 포함)다. 각각 원래 값과 symlink를 푼 값
(macOS `/var/folders/…` = `/private/var/folders/…`)을 모두 쓴다. **사용자 이름**은 홈 디렉터리의
마지막 요소이며 경로 요소(앞뒤가 구분자 또는 끝)로 나타날 때만 찾는다.

## 불변식

- **I1 허용 필드만 나감**: 호스트 밖으로는 허용 필드만 나가고, 자유 텍스트는 fail closed인 발췌
  경로로만 나간다. 나간 발췌는 남은 비밀값 검사를 통과한 전체이거나 `excerpt withheld`이며, 그
  중간은 없다. signature 원문은 나가지 않고 fingerprint 해시 입력으로만 쓴다.
- **I2 알려진 경로 부재**: 발췌와 signature에서 경로 요소 경계(구분자 또는 끝)에서 끝나는 알려진
  경로의 원래 바이트 출현(`file://` URI, `-L/…`, `:`·`;` 목록, 따옴표 안 포함)을 긴 값부터 바꾼다:
  root → 상대 경로, 나머지 → `<gomodcache>`·`<gopath>`·`<tmp>`·`<home>`. I3에 따라 가린 구간과
  겹친 부분만 예외다. 치환 뒤 검사가 알려진 경로나 사용자 이름을 찾으면 그 발췌는 통째로 빠진다.
  그래서 나간 발췌에는 검사가 찾는 형태의 알려진 경로·사용자 이름이 없다.
- **I3 가림 우선**: 비밀값 가림이 경로 치환보다 먼저이며, 경로 치환은 가린 구간 안을 바꾸지
  않는다. 가림 결과는 상수 `[redacted]`라 비밀값이 머신마다 달라도 fingerprint가 같다.
  `[redacted]`와 placeholder는 이후 어떤 단계도 다시 바꾸지 않는다.
- **I4 심층 방어는 보장이 아니다**: 아래 심층 방어의 가림과 검사는 발췌를 쓸모 있게 남기고 놓친
  값을 막는 장치다. I1은 이들의 범위에 기대지 않는다.

**보장이 아닌 것**: 알려지지 않은 절대 경로의 `<abs>/<마지막 요소>` 치환은 경계 기반
best-effort다. 검사가 디코딩하지 못하는 형태로 남은 알려진 경로·사용자 이름도 I2 밖이다.

## 심층 방어

아래 목록은 완전성 주장이 아니다. 범위는 TASK-647 corpus와 property·fuzz 테스트가 검증하며 이
명세가 보장하지 않는다.

- **정확 값 가림**: 알려진 비밀값과 각 줄을 `[redacted]`로 바꾼다.
- **인코딩 변형 가림**: 알려진 비밀값마다 아래 표준 인코딩 결과를 함께 가린다(GitHub Actions가
  secret의 인코딩 변형을 함께 masking하는 방식).
  - Go `%q`·`strconv.Quote`의 따옴표 안 본문.
  - JSON 문자열 escape 본문. `&`·`<`·`>`를 `\u0026` 등으로 바꾸는 HTML escape 적용·미적용 모두.
  - URL percent-encoding: query escape와 path·userinfo escape.
  - base64: 표준과 URL-safe, padding 있음과 없음. 두 alphabet 모두 끝을 자른 shift 0·1·2 변형:
    값 앞에 0·1·2바이트를 붙여 인코딩한 뒤, 접두사가 걸친 앞 문자(shift 1은 2자, shift 2는
    3자)와 끝의 불완전 문자·padding을 잘라 낸다. `base64(user:password)`(HTTP Basic, Docker
    `auth`)처럼 앞뒤에 데이터가 붙어 인코딩된 값을 잡는다. 8바이트 하한은 잘라 낸 변형에 적용한다.
- **경로의 인코딩 형태**: 알려진 경로의 Go `%q`·JSON escape·percent-encoding 형태와 Windows
  경로의 `/` 표기(`file:///C:/Users/John%20Smith/…`)도 I2와 같은 placeholder로 바꾼다.
- **패턴 가림**: bearer 토큰, `Authorization: Basic <token>`, private key 블록, `password=` 형태,
  URL의 userinfo·query 값.
- **남은 비밀값 검사**: 가림과 코드를 공유하지 않는 별도 구현이다. 발췌 원문과, base64(표준·
  URL-safe, 모든 정렬)·percent·JSON·`%q` escape로 보이는 구간을 디코딩한 결과(한 번 더 디코딩한
  결과 포함)에서 알려진 비밀값과, I2와 같은 경계 규칙으로 알려진 경로·사용자 이름을 찾는다.

## 방식과 이유

- **허용 목록과 fail closed**: 인코딩 변형을 열거해 "비밀값이 나타나지 않는다"를 약속하면 입력
  공간이 열려 있어 반례가 끝나지 않는다. 그래서 보장은 무엇이 나가는지(허용 필드)와 의심스러운
  발췌를 통째로 빼는 규칙으로 좁히고, 열거는 심층 방어로 둔다. 원문이 필요한 사람만 발췌를 켠다.
- **정확 값 일치와 상수 치환**: 비밀값·알려진 경로는 모두 이 실행이 아는 값이다. 바이트가 그대로 남는
  문맥(URL 안, 구분 목록, 따옴표)은 원래 값으로 찾고, 바이트가 바뀌는 문맥은 심층 방어의 변형으로 찾는다.
- **비밀값이 먼저**: 다른 변환이 비밀값 일부를 먼저 바꾸면 정확 일치가 깨지고 나머지가 샌다.
  `/`를 담은 base64 키나 webhook URL은 경로로 읽힐 수 있다.
- **root와 겹침**: 값으로 가리는 대상이 위 목록뿐이라 일반 `env_file` 값은 root 경로를 깨지
  않는다. 그러나 sops 값은 비밀이 아니어도 전부 가리므로, sops 값(예: 앱 이름)이 root 경로의
  일부와 같으면 그 부분은 `[redacted]`가 되고 root 전체는 상대 경로로 바뀌지 않는다. 가린
  구간 밖의 홈 접두사 등은 그대로 I2를 따른다. 비밀을 드러내는 쪽이 아니라 정보를 덜 보내는
  쪽의 실패지만, 이때 fingerprint는 머신마다 달라질 수 있다.
- **정규화가 마지막**: `<n>`·`<hex>`로 바뀐 비밀값은 정확 일치로 찾을 수 없고 해시 입력에 남는다.
- **8바이트 하한**: 짧은 값은 평범한 텍스트와 겹쳐 머신마다 출력과 fingerprint를 바꾸고, 검사에서는
  멀쩡한 발췌를 빼게 만든다. GitLab masked variable의 최소 8자와 같은 하한이다.

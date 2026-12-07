# 이슈 트래커 연동: 텍스트 처리 계약

상태: **채택(2026-12-07), 미구현**. 전체 설계는 [이슈 트래커 연동 설계](76-issue-tracker-design.md),
fingerprint와 정규화는 [설정과 dedupe](76-issue-tracker-config.md#fingerprint)가 소유한다.

## 범위

단계 `error`, 경고·finding 메시지, 로그 줄은 이 계약을 지킨 뒤에만 바깥 텍스트(제목·본문·
label·fingerprint 입력)가 된다. 계약은 아래 불변식과 방식 선택이다. 토큰 분리 같은 세부
알고리즘은 계약이 아니며, TASK-647 카드의 적대적 테스트 corpus가 정하고 그 구현 리뷰가 확인한다.
corpus에 없는 입력에서 불변식이 깨지면 corpus에 사례를 더하고 구현을 고친다.

## 입력 목록

**알려진 비밀값**은 다음 값이다.

- `token_env`·`command.secret_env` 값.
- sops로 복호화한 env 입력 값 전부. DVA는 sops 파일 안에서 비밀인 값과 아닌 값을 구분하지
  않는다.
- 이름이 `*TOKEN*`·`*SECRET*`·`*PASSWORD*`·`*KEY*`인 변수 값. 이름 규칙은 DVA 프로세스 환경과
  DVA가 단계에 넘기는 해석된 env 입력(`env_file`·sops·`env` 선언) 양쪽의 변수에 적용한다.

일반 `env_file` 값(`DEBUG=1`, `APP_NAME=…`)은 대상이 아니다.

**인코딩 변형**: 알려진 비밀값마다 아래 표준 인코딩 결과를 함께 등록한다(GitHub Actions가
secret의 인코딩 변형을 함께 masking하는 방식). 각 변형도 정확한 값으로 다룬다.

- Go `%q`·`strconv.Quote`의 따옴표 안 본문.
- JSON 문자열 escape 본문. Go 인코더가 `&`·`<`·`>`를 `\u0026` 등으로 바꾸는
  HTML escape를 적용한 형태와 적용하지 않은 형태 모두.
- URL percent-encoding: query escape와 path·userinfo escape.
- base64: 표준과 URL-safe, padding 있음과 없음. 두 alphabet 모두 끝을 자른 shift 0·1·2
  변형도 등록한다: 값 앞에 0·1·2바이트를 붙여 인코딩한 뒤, 접두사가 걸친 앞 문자(shift 1은
  2자, shift 2는 3자)와 끝의 불완전 문자·padding을 잘라 낸다. `base64(user:password)`(HTTP
  Basic, Docker `auth`)처럼 앞이나 뒤에 데이터가 붙어 인코딩된 값을 잡는다(actions/runner
  `Base64StringEscapeShift1`·`Shift2`에서 착안했고, 뒤에 데이터가 붙은 경우도 잡도록 양끝을
  자른다). 8바이트 하한은 잘라 낸 변형에 적용한다.

8바이트 미만 값(여러 줄 값이면 8바이트 미만 줄, 변형이면 8바이트 미만 변형)은 가리지 않고
`check`·preview가 "secret shorter than 8 bytes is not masked"로 경고한다. 여러 줄 값은 줄마다
변형을 만든다.

**알려진 경로**는 설정 root, `GOMODCACHE`, `GOPATH`, 임시 디렉터리(`TMPDIR`·`os.TempDir()`),
홈 디렉터리(`os.UserHomeDir()`, Windows `USERPROFILE` 포함)다. 각각 원래 값과 symlink를 푼 값
(macOS `/var/folders/…` = `/private/var/folders/…`)을 모두 쓴다.

## 불변식

- **I1 비밀값 부재**: 8바이트 이상인 알려진 비밀값, 여러 줄 비밀값의 8바이트 이상인 각 줄,
  그리고 이들의 8바이트 이상인 인코딩 변형은 어떤 바깥 텍스트에도 나타나지 않는다. 여러 줄
  값은 줄마다 가린다(GitHub Actions가 여러 줄 secret을 줄마다 masking하는 것과 같다).
  redaction은 자르기·로그 발췌·크기 제한보다 먼저 전체 텍스트에 적용하므로, 자른 경계가
  비밀값 가운데에 떨어져도 조각이 드러나지 않는다.
- **I2 알려진 경로 부재**: 알려진 경로는 바깥 텍스트 어디에도 나타나지 않는다. `file://` URI,
  플래그에 붙은 경로(`-L/…`), `:`·`;`로 구분한 목록, 따옴표 안도 같다. 알려진 경로도 Go `%q`·
  JSON escape·percent-encoding 변형과 Windows 경로의 `/` 표기(`file:///C:/Users/John%20Smith/…`)를
  함께 찾는다.
  알려진 경로는 정확한 값이므로, 경로 요소 경계(구분자 또는 끝)에서 끝나는 모든 출현을 긴
  값부터 바꾼다: root → 상대 경로, 나머지 → `<gomodcache>`·`<gopath>`·`<tmp>`·`<home>`.
  I3에 따라 가린 구간과 겹친 부분만 예외다.
- **I3 가림 우선**: 비밀값 가림이 경로 치환보다 먼저이며, 경로 치환은 가린 구간 안을 바꾸지
  않는다. 가림 결과는 상수 `[redacted]`라 비밀값이 머신마다 달라도 fingerprint가 같다.
  `[redacted]`와 placeholder는 이후 어떤 단계도 다시 바꾸지 않는다.
- **I4 패턴은 보조**: bearer 토큰, `Authorization: Basic <token>`, private key 블록,
  `password=` 형태, URL의 userinfo·query 값을 패턴으로 가리는 것은 심층 방어다. 목록에 없는
  비밀값은 보장하지 않는다.

**보장이 아닌 것**: 알려지지 않은 절대 경로를 `<abs>/<마지막 요소>`로 바꾸는 것은 경계 기반
best-effort다. 경계를 잘못 읽은 입력은 사용자 이름을 남길 수 있다. 알려진 경로는 I2로 보장되므로
사용자 홈 아래 경로는 이 한계에 걸리지 않는다.

## 방식과 이유

- **정확 값 일치와 상수 치환**: 비밀값·알려진 경로는 모두 이 실행이 아는 값이다. 정규식으로
  모양을 추측하지 않고 값과 등록한 변형을 찾는다. 바이트가 그대로 남는 문맥(URL 안, 구분 목록,
  따옴표)은 원래 값으로 찾고, 바이트가 바뀌는 문맥(`%q`, JSON, percent-encoding, base64)은 등록한
  변형으로만 찾는다. base64 변형은 끝을 자른 shift 0·1·2로 앞뒤 데이터와 함께 인코딩된 값도 잡는다.
  다른 변환을 거친 뒤 base64한 값(압축, 이중 인코딩)과 등록하지 않은 인코딩(예: 이중 escape,
  다른 언어의 quoting)으로 바뀐 값은 보장 밖이며, 발견하면 변형 목록과 corpus에 더한다.
- **비밀값이 먼저**: 다른 변환이 비밀값 일부를 먼저 바꾸면 정확 일치가 깨지고 나머지가 샌다.
  `/`를 담은 base64 키나 webhook URL은 경로로 읽힐 수 있다.
- **root와 겹침**: 값으로 가리는 대상이 위 목록뿐이라 일반 `env_file` 값은 root 경로를 깨지
  않는다. 그러나 sops 값은 비밀이 아니어도 전부 가리므로, sops 값(예: 앱 이름)이 root 경로의
  일부와 같으면 그 부분은 `[redacted]`가 되고 root 전체는 상대 경로로 바뀌지 않는다. 가린
  구간 밖의 홈 접두사 등은 그대로 I2를 따른다. 비밀을 드러내는 쪽이 아니라 정보를 덜 보내는
  쪽의 실패지만, 이때 fingerprint는 머신마다 달라질 수 있다.
- **정규화가 마지막**: `<n>`·`<hex>`로 바뀐 비밀값은 정확 일치로 찾을 수 없고 해시 입력에 남는다.
- **8바이트 하한**: 짧은 값은 평범한 텍스트와 겹쳐 머신마다 출력과 fingerprint를 바꾼다. GitLab
  masked variable의 최소 8자와 같은 하한이다.

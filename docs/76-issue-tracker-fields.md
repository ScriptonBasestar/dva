# 이슈 트래커 연동: 필드 형식과 근거

상태: **채택(2026-12-07)**. 설정·검증·`preview`·`check`·`--report`와 `command` 어댑터를 구현했다. 무엇이 나가는지는 [텍스트 처리 계약](76-issue-tracker-redaction.md)이,
fingerprint 규칙은 [설정과 dedupe](76-issue-tracker-config.md#fingerprint)가 소유한다. 이 문서는 그
필드들의 형식과 계약의 근거를 소유한다.

## 형식

형식에 맞지 않는 값은 보내지 않고 비워 둔다. fingerprint는 형식과 비밀값 확인을 통과한 이름을 그대로
쓰고, 통과하지 못한 이름은 아는 비밀값·경로를 가린 원문으로 계산해 서로 구분한다.

| 필드 | 형식 |
|---|---|
| `scope`(`ci`) | `<profile>` 또는 `<profile>@<subproject>`. 둘 다 CI 이름 규칙 `^[A-Za-z0-9][A-Za-z0-9_.-]*$`, 각각 200바이트 이하 |
| `scope`(`validate`·`doctor`) | `-` |
| `subject`(`ci`) | 단계 이름(CI 이름 규칙) 또는 `(profile)` |
| `subject`(`validate`) | `category` `^[a-z][a-z0-9_]*$`, 스키마 오류는 [`schema:<path>`](#스키마-경로). 경로도 category도 없는 오류는 `config` |
| `subject`(`doctor`) | 검사 `name`. 출력 가능한 문자로 된 한 줄, 200바이트 이하 |
| `status` | `ci`는 `failed`·`timed_out`, `validate`는 `error`·`warning`, `doctor`는 `failed` |
| 종료 코드 | 단계 `error` 전체가 `exit status <n>`일 때의 `<n>`. 아니면 비운다 |
| commit SHA | 7~64자 소문자 16진수 |
| run ID | 8~32자 소문자 16진수 |
| CI 실행 URL | `https`(`http`는 `CI_SERVER_URL`·`GITHUB_SERVER_URL`이 그럴 때만), userinfo·query·fragment 없음 |
| 이전 항목 `url` | 절대 `http`·`https` URL, userinfo 없음, 공백·제어 문자 없음, 2048바이트 이하 |
| DVA 버전 | `^[A-Za-z0-9][A-Za-z0-9.+_-]{0,63}$` |

`scope`와 `subject`는 형식이 맞아도 [남은 비밀값 검사](76-issue-tracker-redaction.md#심층-방어)를
거친다. 단계·검사 이름에 알려진 비밀값이나 경로가 들어 있거나 비밀값 목록이 불완전하면 그 필드를
비운다. 이때 fingerprint는 비운 값 대신 비밀값을 가린 이름으로 계산한다. 가린 부분만 다른 항목은 하나로 합쳐진다.
라벨도 같은 검사를 거치고, `project_key`에 알려진 비밀값이 있으면 `invalid` 오류로 아무것도 보내지 않는다.

### 스키마 경로

`schema:<path>`의 `<path>`는 `dva validate --json`의 `path`와 같은 DVA 표기다. 스키마 라이브러리의
표기가 바뀌어도 이 형식은 바뀌지 않는다.

- 요소를 `.`로 잇는다. 배열은 0부터 세는 10진수 요소다: `ci.profiles.full.steps.0.run`.
- 문서 최상위는 `(root)`다.
- 요소마다 `^[A-Za-z0-9_-]+$`이고 전체는 200바이트 이하다.
- 벗어나면(키에 공백·`/`·`.`이 아닌 다른 문자, 길이 초과) 상수 `schema:(other)`를 쓴다. 이때는
  메시지 signature만으로 구분한다. `.`이 든 키는 요소 둘로 읽히지만 같은 설정이면 결과가 같다.

## 비밀 이름 규칙

변수 이름을 대문자로 바꿔 비교한다. 다음 중 하나면 그 값을 알려진 비밀값으로 다룬다.

- 이름에 `TOKEN`·`SECRET`·`PASS`·`PWD`·`KEY`·`CREDENTIAL`·`AUTH`·`DSN`·`WEBHOOK`·`JWT`·`SIGNATURE`가 들어 있다.
  `PASS`는 `PASSWORD`·`PASSPHRASE`를 포함한다. 작업 디렉터리인 `PWD`·`OLDPWD`는 제외한다.
- 이름에 `PAT`이나 `SIG`가 한 단어로 들어 있다(`GITHUB_PAT`). `PATH`·`DESIGN`은 아니다.
- 이름이 `tracker.secret_env`에 있다. 규칙에 맞지 않는 이름을 provider와 관계없이 더하는 목록이며,
  `command.secret_env`와 달리 자식에 전달하지 않는다. 병합으로 이 목록들이나 `token_env`가 바뀌어도
  모든 층에서 선언한 이름의 값을 가린다.
- 이름과 관계없이 값에 userinfo가 있는 URL이 있다(`postgres://app:…@db/app`). 값 전체와 다음 부분을
  원문과 percent-decoding한 값으로 각각 가린다. 쉼표·공백으로 이은 URL은 하나씩 본다.
  scheme 없이 쉼표로 이은 호스트 목록(`kafka://u:…@h1,u2:…@h2`)의 비밀번호와 토큰에도 아래 규칙을 호스트마다 적용한다.
  - **비밀번호**: 첫 `:` 뒤부터 각 `@`까지를 모두 후보로 본다. 파서마다 userinfo의 끝을 다르게 읽고
    비밀번호에 이스케이프 안 된 `@`·`/`·`#`가 있을 수 있어서다. 경로에만 `@`가 있는 URL도 비밀값이 된다.
  - **사용자 이름**: 비밀번호가 없거나, 비었거나, 토큰 자리 표시(`x-oauth-basic`·`x-access-token`·
    `x-oauth-token`·`x-token-auth`·`oauth2`·`oauth2accesstoken`·`api_token`·`x`)이거나, 이름이 16바이트
    이상이면 토큰으로 본다. 실제 비밀번호 옆의 더 짧은 이름(`postgres`)은 평범한 텍스트라 가리지 않는다.
    `/`·`?`·`#`가 든 이름과 `host:8443/…`의 host는 사용자 이름으로 보지 않는다.
- URL의 query·fragment에 비밀 매개변수(`token`·`password`·`secret`·`api_key`·`sig` 등)가 있다.
  값 전체와 매개변수 값을 원문과 디코딩한 값으로 가린다. 이름에는 위 변수 이름 규칙을 쓰되 `pwd`는
  비밀번호로 보고, `author`·`keyboard`·`monkey` 같은 일반 단어는 제외한다. 값은 `;`·`#`·`,`·따옴표
  각각에서 자른 후보를 모두 가린다.

env 파일에서 같은 이름이 반복되면 덮인 값도 모두 모은다. `args`·`default_args`의 `NAME=value`·`--name value`와
`{value: …}` 형태에도 같은 규칙을 적용하며, `--env=NAME=value`의 안쪽과 `--set=a=b,c=d`의 각 항목도 본다.
인자는 실행기·셸·공백 기준으로 나눈 결과를 변수를 푼 뒤까지 모두 읽고, 목록은 공백으로 이은 형태도 읽는다. 명령이 든 단어는 다시 나눈다(4단계, 읽기당 1MiB).
열린 따옴표나 한도 초과, 인자·비밀 변수 선언의 `$`·백쿼트는 비밀값 목록을 불완전하게 한다.
비밀 변수의 값 전체가 `$NAME` 하나이고 NAME이 선언 없이 프로세스 환경에만 있으면 예외다.
변수 이름과 관계없이 `$`·백쿼트가 있는 값에 `://`·`@`·비밀 매개변수·이름이 변수인 매개변수(`$NAME=`) 중 하나가 있으면 역시 목록이 불완전하다. 변수가 scheme이나 userinfo를 채울 수
있어서이며(`${SCHEME}://app:$PW@db`), 비밀이 없는 `http://$HOST:$PORT`도 포함한다. 변수가 query의 시작을 담을 수 있어 `?` 없는 `token=$T`도 매개변수로 본다.
이런 표시가 글자로 남지 않은 값(`$A$B`, `${BASE}?$QUERY`)은 URL인지 알 수 없어 걸러내지 못한다.
URL 매개변수는 값당 1MiB까지 읽는다. Jira의 `email_env` 값도 가린다.

`AUTH`는 `GIT_AUTHOR_NAME`에도, `KEY`는 `KEYBOARD`에도 맞는다. 정보를 덜 보낼 뿐이라 예외 목록은 없다.

## command 세부 규칙

[command 어댑터](76-issue-tracker-adapters.md#command-어댑터)의 프로토콜에 더하는 규칙이다.

- 프로그램 이름(argv의 첫 항목)에는 치환자를 쓸 수 없고, `{id}`는 `comment`·`reopen`·`status`에서만
  쓴다. 트래커가 정한 id가 실행할 프로그램을 고르지 못하게 한다. 어기면 검증 오류다.
- 제목·본문을 argv에 넣지 않는 이유는 프로세스 목록 노출과 따옴표 문제다.
- `env`·`secret_env` 값은 DVA 프로세스의 환경에서만 읽는다. `secret_env` 변수가 없거나 비어 있으면
  자식을 시작하지 않고 `auth`로 실패한다. 없는 `env` 변수는 넘기지 않는다.
- `check` 요청의 fingerprint는 `project_key`로 만든 점검용 값이며 어떤 문제와도 맞지 않는다.
- 종료 0인데 `error`가 있거나 필요한 `items`·`check`가 없으면 `protocol` 오류다. 0이 아닌 종료의
  `kind`를 모르면 역시 `protocol`이다.
- `id`는 200바이트 이하의 JSON 문자열이고, 공백·제어 문자가 없고 `-`로 시작하지 않는다. 어기거나
  비밀값이 들어 있으면 `protocol` 오류다. http(s)가 아니거나 비밀값이 들 수 있는 `url`은 버리고
  경고한다. 비밀값 목록이 불완전하면 모든 `url`을 버린다.
- 한 실행의 전체 제한 시간에는 `check`도 포함된다. 시간이 다 되면 남은 항목은 각각 오류로 남긴다.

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
- **사용자 이름에는 하한이 없음**: 비밀값 하한과 달리 두지 않는다. 하한이나 제외 목록을 두면 그
  머신에서 I2의 "사용자 이름이 없다"가 거짓이 된다. `dev`·`ci`처럼 흔한 이름에서는 발췌가 자주
  빠지지만 정보를 덜 보내는 쪽의 실패이고, 제목·본문의 허용 필드는 그대로 나간다. 나중에 제외 목록을
  더하는 변경은 되돌릴 수 있으나 이미 보낸 이름은 되돌릴 수 없다.

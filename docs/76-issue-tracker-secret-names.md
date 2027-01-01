# 이슈 트래커 연동: 비밀 이름 규칙

상태: **채택(2026-12-07)**, 구현 완료. 어떤 값을 비밀값으로 보고 언제 비밀값 목록을 불완전하다고 보는지 소유한다.
찾은 값을 어떻게 가리는지는 [텍스트 처리 계약](76-issue-tracker-redaction.md)이 소유한다.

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
이름 일부만 변수인 매개변수(`${P}en=$B`)와, 공백으로 나눈 접속 문자열에서 첫 이름이 아닌 것(`host=db password=$B`)도 걸러내지 못한다.
URL 매개변수는 값당 1MiB까지 읽는다. Jira의 `email_env` 값도 가린다.

`AUTH`는 `GIT_AUTHOR_NAME`에도, `KEY`는 `KEYBOARD`에도 맞는다. 정보를 덜 보낼 뿐이라 예외 목록은 없다.

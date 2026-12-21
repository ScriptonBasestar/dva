# 장비와 CI 사이에서 검증 공유

기본값은 장비별 로컬 실행이다. 참여하는 셸, 큐 접수기, drain, GitLab Runner와
Pipechain 단계에 운영자가 `DVA_CI_FEDERATION_FILE`을 지정한다. 각 CI 단계는
검사를 직접 실행하는 대신 같은 `dva ci PROFILE`을 호출한다. 이미 시작한 일반
GitLab 작업을 웹훅으로 가져오지는 않는다.

정책 JSON의 예시는 다음과 같다. 실제 키와 토큰은 저장소 밖에 둔다.

```json
{
  "endpoint": "https://ci.example.org/api/v1/verification/coordinate",
  "repository": "ssh://git@example.org/team/product.git",
  "environment": "linux-amd64-image-v4",
  "policy": "team-verification-v1",
  "target": "refs/heads/develop",
  "token_file": "/etc/dva/worker.token",
  "signing_key_file": "/etc/dva/worker.ed25519",
  "trusted_public_keys": ["<base64 Ed25519 public key>"]
}
```

정책, 토큰과 개인키는 현재 사용자 소유의 0400 또는 0600 일반 파일이어야 한다.
개인키는 64바이트 Ed25519 키의 표준 Base64 인코딩이다. 신뢰 목록에는 자신의
공개키도 넣는다. 신뢰하는 전용 실행 환경에서만 활성화한다. 같은 사용자 권한으로
실행하는 검사 코드가 개인키 파일을 읽을 수 있으므로 외부 기여자의 임의 코드를
실행하는 Runner에는 키를 제공하지 않는다. Windows에서는 이 정책을 사용할 수 없다.

- 저장소 origin URL은 정책과 정확히 일치해야 한다. 작업별 자격증명이 들어간 URL은
  공유하지 않는다. 운영자는 도구, 이미지, 일반 환경 변수와 허용된 검사가 동등할 때만
  같은 환경·정책 식별자를 부여한다. 정책이나 신뢰 범위를 변경하면 식별자도 바꾼다.
- 커밋, 입력 지문, 기준 커밋, 설정과 프로필, env_file, 하위 프로젝트, 계약과 범위,
  OS·아키텍처 및 큐 준비 단계 유무가 일치해야 한다. 변경된 직접 작업본, 부분 검사,
  외부 Git 입력과 `--fresh`는 공유 모드에서 거부한다.
- `dva ci full --queue --executor builder-1`로 등록하고 요청자 drain이 원격으로 전달한다.
  대상 장비에서 같은 커밋을 깨끗하게 준비하고 `dva ci worker full --executor builder-1`로
  한 건을 로컬 큐에 넣는다. 기준과 하위 프로젝트가 있으면 양쪽에 같은 값을 지정한다.
  worker는 소스를 내려받거나 브랜치를 바꾸지 않는다. 실행과 결과 동기화에는 양쪽의
  기존 큐 drain을 주기적으로 실행해야 한다. 프로필·후보가 다른 작업은 가져오지 않는다.
- 실행권을 받지 못하면 검사하지 않는다. 서명된 성공·실패는 다음 drain에서 요청별
  영수증으로 저장하며 `shared_run`이 원본 실행을 가리킨다. 대기 요청 취소는 원격
  실행을 중단하지 않는다. 네트워크 오류나 증빙 불일치는 통과로 처리하지 않는다.
- 실행자 응답이 끊긴 경우 운영자가 실제 종료를 확인한 뒤 서버의 `confirm_stopped`로
  해당 세대를 해제한다. 종료 결과의 무효화는 서버의 `retry` 권한이 필요하다.
  로컬 `--rerun`은 중앙 결과를 지우지 않는다.

공유 검증의 `DVA_BASE`는 전체 커밋 ID만 허용한다. 비동기 큐에서는 같은 값을
`--base`로 명시한다. 대기 중 선언된 환경 파일이 바뀌면 결과를 수락하지 않는다.
단계에서 기준을 재정의하거나 `ci-inputs.json`으로 형제 저장소 준비를 요구하면 공유 실행을 거부한다.

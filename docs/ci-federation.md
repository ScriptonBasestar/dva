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

## 전용 서버 없이 성공 결과 공유하기

기존 S3 호환 버킷을 쓸 때는 참여할 저장소의 셸과 큐 접수기, drain에
`DVA_CI_RECEIPT_FILE`을 지정한다. 값은 체크아웃 밖의 운영자 정책 파일 절대 경로다.
`DVA_CI_FEDERATION_FILE`이 설정돼 있으면 기존 조정 서버 경로가 우선한다.
두 방식의 영수증은 서로 사용할 수 없다.

```json
{
  "repository": "https://example.org/team/product.git",
  "environment": "linux-amd64-image-v4",
  "policy": "ci-v1",
  "target": "refs/heads/develop",
  "trusted_public_keys": ["<Base64 Ed25519 public key>"],
  "s3": {
    "aws_cli": "/usr/local/bin/aws",
    "endpoint": "https://storage.example.org",
    "bucket": "ci-receipts"
  }
}
```

위 예시는 읽기 전용이다. 신뢰하는 전용 실행 장비만 최상위에
`signing_key_file`을 추가하고 해당 공개키를 신뢰 목록에 포함한다. 앞의 정책 파일과
키 소유권, 권한, 환경 동등성 조건이 적용된다. AWS CLI v2는 체크아웃 밖에 설치한다.
AWS 인증은 장비의 기존 설정으로 처리한다. 버킷의 `dva/receipts/v1/`에 대해
조회 장비는 GetObject, 게시 장비는 추가로 PutObject가 필요하다. 로그와 환경 값은
올리지 않는다. 보관 기간은 버킷 수명 주기 정책으로 관리한다.

표준 계약의 전체 `full`, `integrate`만 조회한다. `dev`, `commit`, 부분 실행,
외부 Git 입력 또는 `--fresh` 사용 시 이 저장소를 건너뛴다. 앞의 커밋과 기준,
환경 및 입력 조건에 DVA 실행 파일의 SHA-256도 포함한다. 같은 소스라도 바이너리가 다르면 공유하지 않는다. 큐 준비 단계가 있으면 직접 실행과
구분한다. 저장소·정책 오류나 변경된 작업본은 공유 실행의 전제 조건을 충족하지 않는다.
큐에 등록한 정책을 drain에서도 유지한다.

서명과 입력이 일치하고 종료 후 24시간 이내인 성공 결과만 재사용한다. 이때
로컬 기록의 `shared_run`이 원 실행을 가리킨다. 영수증 누락, 만료, 서명 불일치,
저장소 통신 실패 시 로컬 검사를 실행한다. 업로드 실패 시 경고하고 로컬 결과를
유지한다. 전송은 호출당 5초로 제한한다. 실패는 게시하지 않으며 동시 실행을
잠그지 않는다. 정책을 폐기할 때는 정책 식별자를 바꿔 이전 결과의 재사용을 막는다.
기존 배포 승인과 운영 검증 절차는 그대로 적용한다.

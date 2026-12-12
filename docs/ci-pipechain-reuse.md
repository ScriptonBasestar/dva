# Pipechain 실행 결과 재사용

`dva ci reuse`는 명시한 Pipechain CLI로 기존 실행을 조회하고 별도로 지정한 영수증 검증기로 서명을 확인한다. 조회와 검증이 모두 성공한 뒤 동일한 실행이 여전히 최신인지 다시 조회한다. 로컬 검사를 실행하거나 원격 작업을 새로 제출하지 않는다.

```sh
dva ci reuse --project PROJECT_UUID --branch BRANCH --ref-type branch \
  --pipechain /absolute/path/pipechain --verifier /absolute/path/verification-receipt \
  --plan PLAN.json --public-key ISSUER_PUBLIC.pem --envelope RECEIPT.json
```

계획과 공개 키는 검증 정책을 관리하는 측이 제공한다. 도구 경로는 신뢰할 수 있는 절대 경로로 지정한다. 관리 체크아웃은 `--managed --repository-url URL --provider PROVIDER`도 필요하다. Pipechain 서버의 정확한 입력과 정책 digest, 성공 상태, 영수증의 발급자와 유효 기간이 모두 일치해야 성공한다. 찾지 못한 작업, 대기·실패, 오래된 결과, 조회 오류와 검증 오류는 성공으로 처리하지 않는다. 전체 시간 제한은 `--timeout`으로 지정하며 기본 30초, 최대 5분이다.

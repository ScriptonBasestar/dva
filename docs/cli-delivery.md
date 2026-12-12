# CLI 전달 계약 확인

[`engineering.json`](../engineering.json)은 Go CLI `dva`를 선언한다. `make build`가 `cmd/dva` 의존 그래프의 순환 참조와 Go internal 접근 경계를 확인한다.
설치 시에는 `dva version --json`의 커밋과 실제 설치 파일 해시를 기록한다.

`make check-component-delivery` 또는 `dva ci component-delivery`로 명시적으로 검사한다.
Git과 uv가 필요하며 아래 입력을 사용한다. 기본 빌드와 일반 CI에는 추가 입력이 필요 없다.

- `ENGINEERING_DEFINER`는 선언에 고정한 `engineering-definer`의 깨끗한 절대 경로다.
- `DEPLOYMENT_DEFINER`는 Make 대상에 고정한 `deployment-definer`의 깨끗한 절대 경로다.
  두 경로는 신뢰하는 checkout을 사용하고 배포 계약의 잠금 환경을 미리 준비한다.
- `DELIVERY_RECORD`는 `deployment-definer:docs/component-delivery.md`에 따른 JSON 파일이다.
  제품과 소스 저장소는 `dva`, 컴포넌트는 `dva`, 소스 커밋은 현재 HEAD로 맞춘다.
  공개 유통은 `distribution`, 설치 대상까지 관측한 경우는 `managed`로 기록한다.

배포 계약의 `check-consumer-delivery`가 제품 선언과 전달 기록의 일치 여부를 확인한다.
산출물 생성, 게시, 설치, 서명 확인은 별도 절차다.
장비별 기록과 로컬 경로는 커밋하지 않는다.

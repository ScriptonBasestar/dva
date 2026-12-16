# CLI 전달 계약 확인

[`engineering.json`](../engineering.json)은 Go CLI `dva`를 선언한다. `make build`가 `cmd/dva` 의존 그래프의 순환 참조와 Go internal 접근 경계를 확인한다.
설치 시에는 `dva version --json`의 커밋과 실제 설치 파일 해시를 기록한다.

## 에이전트 인터페이스 범위

선택 계약의 대상은 로컬 설정을 읽는 `dva manifest --json`과
`dva manifest --llm`이다. 조회는 외부 네트워크나 대상 상태를 변경하지 않는다.
설정 파일을 찾지 못하거나 읽지 못하면 오류와 비영 종료 코드로 구별한다.
`--llm`은 명령 목록을 표시 한도로 요약하며 `--json`은 전체 결과를 제공한다.
같이 지정하면 `--json`이 우선하고 `DVA_OUTPUT=llm`보다 명시 선택이 우선한다.
종료 코드 0은 조회 성공이며 목록이 비어 있어도 성공이다.

명령 목록·설명·플래그는 manifest와 개별 `dva <command> --help`에서 확인한다.
설정에 따라 실행 가능한 실제 대상과 접근 경로는 호출 전에 다시 확인한다.
manifest 자체에는 승인이 필요하지 않으며 자식 명령의 실행 권한을 부여하지 않는다.
명령별 필수 입력과 변경 영향은 [사용법](../USAGE.md)의 해당 명령을 확인한다.

그 밖의 명령, 외부 프로그램의 출력과 파일·영수증은 이 선택 범위에 포함하지
않는다. 특히 배치 변경, 복구, 비동기 실행과 스트리밍은 선언하지 않는다.
`manifest --format`의 JSON/YAML 선택과 그 밖의 형식 동작도 별도 범위다.
`--llm`과 `--json`의 출력은 설정에 기록된 명령과 대상 정보를 포함할 수 있으므로
설정에는 비밀값을 직접 기록하지 않는다. 생성 결과의 공유 범위는 사용자가 정한다.

실제 프로세스 테스트는 합성 설정의 명령 목록과 빈 목록, 표시 한도와 전체
조회, 오류와 종료 상태를 확인한다. 결과 요약의 부분 실패·미확인은 합성
입력을 사용하는 별도 단위 검사로 다룬다. 외부 연결 단절이나 복구를 검증했다는
뜻은 아니다.

`make check-component-delivery` 또는 `dva ci component-delivery`로 명시적으로 검사한다.
Git과 uv가 필요하며 아래 입력을 사용한다. 기본 빌드와 일반 CI에는 추가 입력이 필요 없다.

- `ENGINEERING_DEFINER`는 선언에 고정한 `engineering-definer`의 깨끗한 절대 경로다.
- `DEPLOYMENT_DEFINER`는 Make 대상에 고정한 `deployment-definer`의 깨끗한 절대 경로다.
  두 경로는 신뢰하는 checkout을 사용하고 배포 계약의 잠금 환경을 미리 준비한다.
- `DELIVERY_RECORD`는 `deployment-definer:docs/component-delivery.md`에 따른 JSON 파일이다.
  제품과 소스 저장소는 `dva`, 컴포넌트는 `dva`, 소스 커밋은 현재 HEAD로 맞춘다.
  공개 유통은 `distribution`, 설치 대상까지 관측한 경우는 `managed`로 기록한다.

배포 계약의 `check-application`이 구조 선언을 읽어 CLI 전달 기록 검사를 선택한다.
산출물 생성, 게시, 설치, 서명 확인은 별도 절차다.
장비별 기록과 로컬 경로는 커밋하지 않는다.

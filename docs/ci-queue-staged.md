# 스테이징한 변경 예약

커밋 전에 필수 검사를 예약하려면 프로젝트가 선언한 프로필로 실행한다.

```sh
dva ci <profile> --queue --staged --queue-purpose required
dva ci <profile> --queue --staged --base <전체 SHA> --queue-purpose required
```

Git 인덱스 전체를 트리로 고정하고 현재 `HEAD`를 부모로 하는 로컬 커밋을 만든다.
브랜치와 `HEAD`는 그대로 유지한다. 같은 파일에 스테이징한 변경과 추가 편집이 함께 있으면
인덱스에 기록된 내용만 포함한다. 미추적 파일도 제외한다. 인덱스의 트리가 `HEAD`와 같으면
`invalid_request`로 거절한다.

`--queue-purpose`는 `required` 또는 `user`로 지정한다. `--policy all`을 자동 적용하며
명시할 수도 있다. 다른 정책이나 `--head`, `--wait`, `--queue-series`, `--executor`와는
함께 쓸 수 없다. 비교 기준은 프로필의 요구에 따라 `--base`로 지정한다.

접수한 요청의 `head`는 검사용 커밋, `staged_tree`는 인덱스 트리, `staged_parent`는
접수 시점의 `HEAD`다. `dva ci queue show <요청 ID> --json`에서 세 값을 확인한다.
이후 편집이나 스테이징은 이미 접수한 요청에 영향을 주지 않는다.
`dva ci queue result <요청 ID>`로 결과를 확인한다. `pending`과 `running`은 대기 또는 실행 중이다.
실행기는 검사용 커밋을 분리된 작업 트리에 체크아웃한다. 원래 인덱스와 작업 파일의 차이는 재현하지 않으므로
`git diff --cached`를 사용하는 검사는 원래 작업 트리에서 따로 실행한다.
나중에 만든 커밋에 결과를 적용할 수 있는지는 해당 검증 규칙에 따라 별도로 판정한다.

로컬 큐는 같은 부모와 트리에 같은 검사용 커밋을 만든다. 요청별 Git 참조
`refs/dva/ci/staged/<요청 ID>`로 대기·실행 중 객체를 보호하며 종료 상태 저장 후 참조를 삭제한다.
원격 실행과 대체 인덱스는 지원하지 않는다. [비동기 요청 규칙](ci-queue-requests.md)도 적용된다.

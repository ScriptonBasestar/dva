# CI 이력 분석

이력 조회는 검사를 실행하지 않는다. `stats`와 `history --timing-summary`의 `verification`은
미검증 단계 수, 해당 실행 수, 그 외 실패·시간 초과 단계 수를 센다. 한 실행에 두 종류가
섞일 수 있다. `show`에서 기록된 `unverified_exit_code`를 확인한다. 실패 판정은 유지한다.

`dva ci history`는 프로젝트 설정 없이 현재 저장소의 `full` 기록을 조회한다.
Git 저장소 식별자를 얻지 못하면 현재 디렉터리와 정확히 일치하는 기록을 조회한다.
`--profile dev`처럼 프로필을 바꾸거나 `--root` 또는 `--repository-local-id`로
범위를 지정한다. 같은 이름의 프로필은 `dva ci run history`로 실행한다.
두 selector는 함께 사용할 수 없다. `--repository-local-id current`는 현재
clone의 Git common directory를 공유하는 worktree를 연결하며 다른 clone의 동등성을 뜻하지 않는다.
완료된 단계의 기록 시간과 실행별 느린 단계 최대 다섯 개를 보여준다. 미완료 시간은
null이며 단계 시간 합은 병렬 작업의 전체 경과 시간이 아니다.
재사용 여부가 executed 또는 bypassed로 확인된 단계만 느린 실행 순위에 넣는다.
reused는 원본 실행 ID를 보존하며, 재사용 정보가 없는 과거 단계는 unknown으로 표시한다.

두 분석 출력의 `observations`는 선택된 실행마다 admission과 단계별 상태,
admission, 출력 관측 및 기록된 작업 디렉터리·worker 예산을 보여준다. 누락된
관측은 null이며 미측정이다. 전체 단계 관측은 10,000개까지 투영하고 각 실행의
`omitted_steps`에 생략 수를 기록한다. 출력이나 명령 원문은 읽지 않는다.

legacy receipt에는 host·설정·캐시와 repository ID가 없을 수 있다. 신규 Observability는
장비·OS·설정 형태 지문·로컬 clone ID 등을 기록하지만 전체 명령·설정의 동등성은 증명하지
못하고 캐시 상태는 unknown이다. 따라서 실행 간 성능 변화의 근거로 단정하지 않는다. repository ID가 없는 과거 기록을 현재 clone에 임의로 귀속하지 않는다.

단계 프로세스의 CPU·RSS 통계 외에 전체 실행의 자원 귀속·구간별 대기·준비·전체 provenance·자동 예약은
제공하지 않는다. 기존 기록의 빠진 값은 0으로 취급하지 않는다. receipt와 로그에는
민감한 경로가 있을 수 있으므로 자동 게시하지 않는다.

## 내장 조회 명령

터미널에서는 표를 출력한다. 파이프와 파일 리디렉션 또는 `--json`은 JSON을 출력한다.
현재 시점의 실시간 상태는 `dva ci status`에서 확인한다. 이력은 저장된 시점의 기록이다.
프로젝트 프로필이 내장 명령과 겹치면 `dva ci run <profile>`을 쓴다.

| 명령 | 조회 범위 |
| --- | --- |
| `dva ci history --since 7d --status failed --limit 20` | 지난 7일 이내 시작한 실패 기록 중 최신 20건 |
| `dva ci show <id>` | 실행 시간, 자원 대기, 단계 및 하위 검사 시간, 의존 경로 |
| `dva ci compare <before> <after>` | 단계 이름별 두 기록과 뒤 실행에서 앞 실행을 뺀 차이 |
| `dva ci stats --profile full --since 24h` | 상태·분포와 [하위 비용](ci-history-recorded-ranking.md) |

`history`와 `stats`는 시작 시각·상태로 거른 뒤 최신순으로 개수를 제한한다.
`show`와 `compare`는 장비 내 고유한 8~32자리 소문자 16진수 실행 ID를 받는다.
로그는 열지 않는다. 단계 추가·삭제나 시간 누락 시 차이는 null이다.
전체 성공과 그래프가 있으면 단계 시간과 의존 관계로 최장 경로를 구한다.
슬롯 대기·하위 검사 시간은 따로 더하지 않는다. DVA 경과 시간은 외부 래퍼 준비·정리를 제외한다.

`dva-ci-stats/1`은 완료된 성공 기록을 프로필 해시, 호출 방식, 저장소, 호스트, OS와
아키텍처, DVA 리비전, 캐시 관측값, fresh 여부, 자원 정책과 단계별 재사용 상태로 나눈다.
최근접 순위 P50은 3건, P95는 20건 미만이면 null이다.
`step_resources`는 단계·worker 예산별 CPU 시간과 최대 RSS를 집계한다. 자식 포함 범위는 OS마다 다르다.
캐시 unknown은 별도다. 소스·부하가 다를 수 있어 회귀 판정이나 검사 생략에 쓰지 않는다.
원본 기록은 조회로 삭제하지 않는다. 필터 전 읽기 오류는 요약과 통계의 `read_exclusions`로 알린다.

터미널의 FINISHED는 시작·종료 시각이 모두 기록된 단계 수와 전체 단계 수다.

`admission_outcomes`는 시간 초과 등 모든 입장 결과를 등급·우선순위·정책별로 센다.
`missing_admission`은 입장 정보 누락 건수다. 장비 잠금과 자원 배정별 측정 수,
최대 대기 시간과 실행 ID를 표시한다. 두 최대치는 다른 실행일 수 있어 합산하지 않는다.
성공 실행의 `observed_groups`는 별도로 유지한다.

통계의 자원 대기와 실행 시간은 각자 유효한 관측값만 센다. `recent_median_change`는
최신 세 관측값의 중앙값에서 그 이전 세 관측값의 중앙값을 뺀 값이다.
6건 미만이면 null이다. 양수는 소요 시간 증가를 뜻한다. 그룹별 최신 실행 ID로 세부 단계를 확인한다.
[주간 관측](../monitors/MON-002.md)에서 조회 비용과 보존 검토 기준을 관리한다.

예약 시각과 재시도 종료가 없는 일반 로컬 실행은 observability-definer의 예약 batch로
발행하지 않는다. 실행 시작 시각을 예정 시각으로 대신 사용하지 않는다.

## 반복 분석 요약

`dva ci history --repository-local-id current --profile full --timing-summary` 또는
`--root <정확한-root> --profile <프로필> --timing-summary`는 검사를 실행하지 않고
`dva-ci-history-summary/1` JSON을 반환한다. 두 선택자는 함께 쓸 수 없다.
`selection_count=0`은 빈 선택이지 검사 성공이 아니다.

`disposition_counts`의 executed는 bypassed를 포함한다. 전체 `cache_lookups`와 단계별
`step_cache_lookups`의 `hit_rate`는 hits/(hits+misses)다. bypassed·unknown은 제외하며
조회가 없으면 null이다. `miss_reasons`의 miss는 키 부재, unknown은 사유 누락·미인식이다.
`conditions`는 실행 조건과 제외 사유를 보여준다.
`current_longest_steps`는 재사용·미확인을 포함한 실행별 완료 시간 상위 다섯 단계다.
`reuse_disposition`을 확인하며 실행 간 비교나 병렬 단계 합으로 읽지 않는다.
누락된 repository ID는 선택된 실행에 귀속하지 않고 제외 사유로 센다.

[장비 상태와 시간 초과](ci-host-observations.md)에서 `host_before`, `host_after`, `timeouts`의 해석을 확인한다.

기존 `history --timing-summary`에서 사용하는 설정 형태 지문은 전체 명령·설정을 증명하지 못한다. 따라서 캐시나
장비가 같아 보이더라도 `eligible_sample_count=0`, `cohorts=[]`, `sparse=true`이며
백분위나 자동 정책 변경은 없다. 수신한 completeness 값도 자체 증명이 아니다.
`read_exclusions`는 selector를 적용하기 전에 잘못되거나 너무 크거나 일반 파일이
아닌 receipt의 개수를 표시한다. 디렉터리는 256개씩 읽으며 개별 파일은 4 MiB까지
검사한다. 선택한 유효 receipt만 10,000건·원본 합계 64 MiB 한도에 포함한다.
한도를 넘으면 부분 결과를 반환하지 않고 오류로 종료한다. 같은 디렉터리의 다른 프로젝트와
프로필은 선택 한도를 소모하지 않지만 제외 건수를 확인하기 위해 파일 검사는 수행한다.
POSIX 지원 플랫폼에서 소유한 비공개 디렉터리·receipt만 열고 링크와
특수 파일을 거부한다. 지원하지 않는 플랫폼은 읽기를 생략하고 제외 사유를 남긴다.
로그·이벤트는 읽지 않는다. 보존·삭제 계획이나 파일 삭제는 제공하지 않는다.

선택한 기록에 형식이 유효한 예약 ID가 있으면 `request_runs`에 예약 ID별 실행 ID 목록을
시작 시각의 최신순으로 제공한다. 조회마다 메모리에서 만들며 원본 기록을 변경하지 않는다.
실행 ID로 `observations`와 `current_longest_steps`를 대조한다. `--root`는 실행 경로이므로
별도 작업 폴더에서 실행한 예약은 요청 경로와 다를 수 있다. 목록에 없는 예약의 결과나
대기열의 최종 판정은 이 요약만으로 알 수 없다.

실행 중 native 관측은 감독자 주기의 receipt를 읽으므로 최신 이벤트보다 늦을 수 있다.
관측 시각과 누락된 시작·종료 이벤트의 의미는 [native 단계 관측](ci-native-stages.md)을 따른다.
명령·설정·캐시를 식별하는 새 receipt 스키마와 장비
공통 스케줄러는 이 명령이 제공하지 않는다. 이들은 별도 소유 작업과 검증이 필요하다.

## 관제용 실행 기록 동기화

`dva ci status --root /work/app --root /work/lib --json`은 요청의 원래 작업
경로를 기준으로 필터링한다. 요청 식별자와 경로가 없으면 실행 경로를 사용한다.
절대 경로를 사용하며 심볼릭 링크를 해석한다. 플래그가 없으면 기존 배열을 유지한다.

`--delta`는 하나 이상의 `--root`와 표준 입력의 JSON 객체(최대 16 MiB)가 필요하다.
첫 입력은 `{}`, 이후에는 누적 버전 객체를 전달한다. 응답의 `removed` 키를 먼저 삭제하고
`versions` 항목을 추가한다.
`reports`는 변경된 기록과 잠금 재검사가 필요한 대기·실행 기록이다.
`versions`의 값은 재사용할 실행 ID이며 빈 값은 범위 밖이다. 이전 결과에서
누적 객체의 ID만 유지하고 reports로 교체·추가한다. 사라진 ID는 제거한다.
버전은 범위와 파일 메타데이터에 종속된 캐시 키다. 검증 증거로 쓰지 않는다.
소비자는 캐시 유실이나 경로 변경 시 빈 객체부터 다시 조회한다.

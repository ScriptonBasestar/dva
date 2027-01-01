# Grafana로 CI 메트릭 보내기

DVA는 끝난 CI 실행과 단계의 시간을 Grafana가 읽는 메트릭 저장소로 보낼 수 있다.
Grafana는 데이터를 저장하지 않고 저장소를 조회하므로, 보내는 대상은 Grafana 주소가 아니라
데이터소스로 연결한 저장소의 주소다. 지금 지원하는 저장소는 VictoriaMetrics다.

## 켜는 방법

`~/.config/dva/ci-metrics-export.json`을 만든다. `XDG_CONFIG_HOME`이 있으면
`$XDG_CONFIG_HOME/dva/ci-metrics-export.json`이다. 본인 소유의 일반 파일이어야 하며,
심볼릭 링크와 하드 링크, 다른 사용자가 쓸 수 있는 파일은 거부한다. Windows는 지원하지 않는다.

```json
{
  "provider": "victoriametrics",
  "url": "https://metrics.example.com"
}
```

| 키 | 의미 |
|---|---|
| `provider` | 필수. `victoriametrics` |
| `url` | 필수. 저장소의 기본 주소. DVA가 `/api/v1/import/prometheus`를 붙인다 |
| `token_env` | bearer 토큰을 담은 환경 변수의 **이름**. 토큰 값은 파일에 적지 않는다 |
| `ca_file` | 사설 인증 기관 인증서(PEM)의 절대 경로. 1 MiB 이하의 일반 파일이며 심볼릭 링크도 된다 |
| `insecure_http` | `true`면 loopback이 아닌 주소에도 `http`를 허용한다 |

모르는 키와 중복 키, 자격 증명이나 질의 문자열이 든 `url`은 오류다.

```bash
dva ci metrics-export --dry-run
```

`--dry-run`은 보낼 표본을 최대 20줄 보여 주며 접속하지도 기록하지도 않는다.
파일을 지우면 전송이 꺼진다.

## 언제 무엇을 보내는가

- `dva ci <profile>`과 `dva ci queue drain`이 결과를 출력한 뒤 자동으로 보낸다. 자동 전송은 최대
  5초, 200건이다. `dva ci metrics-export`는 남은 실행을 모두 보낸다.
- 어떤 `url`로 처음 전송을 시도할 때 그 설정 파일의 수정 시각을 시작점으로 기록하고, 그 뒤에 끝난 실행만
  보낸다. 이전 실행은 `dva ci metrics-export --since 7d`처럼 명시할 때만 보낸다.
- 같은 `url`로 파일을 고치거나 지웠다 다시 만들어도 시작점은 그대로여서, 꺼 둔 동안 끝난 실행도
  보낸다. 그 실행을 빼려면 파일을 다시 만들기 전에 아래의 `.metrics-export-v1`을 지운다.
- 시작점과 보낸 기록은 지금 쓰는 `url` 하나의 것만 남긴다. 다른 `url`로 바꾸면 새로 시작하고, 원래
  `url`로 되돌려도 이전 기록은 없다. 못 보낸 실행은 `--since`로 보내며 일부는 두 번 갈 수 있다.
- 진행 중인 실행은 끝난 뒤에 보낸다. 다른 실행의 결과를 공유한 기록과 임시 디렉터리에서 돈
  실행은 보내지 않는다. 임시 디렉터리는 실행마다 새 저장소로 보여 시계열을 계속 늘린다.
- 보낸 실행은 receipt 디렉터리의 `.metrics-export-v1`에 기록해 다시 보내지 않는다. 저장소가 받은 뒤
  응답이 끊기거나 이 기록을 제때 남기지 못하면 같은 실행을 다시 보낼 수 있다. 기록이
  계속 실패하면 전송할 때마다 되풀이된다.

전송이 실패하면 stderr에 경고 한 줄을 남긴다. 검사 판정, 종료 코드, receipt는 바뀌지 않는다.
실패한 실행은 남겨 두고, 자동 전송은 5분 뒤부터 다시 시도한다. 저장소는 2xx로 답하고도 일부 줄을
버릴 수 있으므로 DVA의 전송 성공이 저장까지 증명하지는 않는다.

설정 파일이나 receipt 디렉터리가 응답 없는 네트워크 경로에 있어도 자동 전송은 5초 안에 포기한다.
이때는 5분 대기를 기록하지 못할 수 있어 다음 실행도 다시 시도한다.

## 메트릭

| 이름 | 값 | 고유 라벨 |
|---|---|---|
| `dva_ci_run_duration_seconds` | 실행 전체 시간(자원 대기 포함) | `status` |
| `dva_ci_run_resource_wait_seconds` | 자원을 기다린 시간 | `status` |
| `dva_ci_run_execution_seconds` | 자원을 얻은 뒤의 시간 | `status` |
| `dva_ci_step_duration_seconds` | 단계 시간. 건너뛴 단계는 없다 | `step`, `status`, `reuse` |

공통 라벨은 `profile`, `subproject`, `trigger`, `repository`, `repository_id`, `host`, `os`, `arch`다.
값이 없는 라벨과 측정하지 못한 시간은 0으로 채우지 않고 생략한다. `reuse`는 이전 결과를 재사용한
단계만 `reused`이고, `--fresh`처럼 재사용하지 않고 실제로 실행한 단계는 모두 `executed`다.

위 표와 공통 라벨의 값은 모두 전송된다. 프로필·하위 프로젝트·단계의 이름, 실행 계기(`trigger`), 저장소
이름과 식별자(`repository_id`), 장비 이름, 운영체제, CPU 아키텍처, 그리고 상태·재사용 여부·시각이다.
실행 ID, commit, 브랜치, 경로, 명령, 로그, 오류 문구, 환경 변수는 전송하지 않는다.

## Grafana 조회식

실행마다 끝난 시각에 점 하나를 남긴다. 계속 갱신되는 값이 아니므로 `rate` 대신 범위 함수를 쓴다.

```promql
# 프로필별 하루 실행 수와 실패 수
sum by (profile) (count_over_time(dva_ci_run_duration_seconds[1d]))
sum by (profile) (count_over_time(dva_ci_run_duration_seconds{status!="succeeded"}[1d]))

# 가장 오래 걸린 단계 10개(재사용 제외)
topk(10, max by (repository, step) (max_over_time(dva_ci_step_duration_seconds{reuse="executed"}[7d])))

# 저장소별 평균 자원 대기 시간
sum by (repository) (sum_over_time(dva_ci_run_resource_wait_seconds[1d]))
  / sum by (repository) (count_over_time(dva_ci_run_resource_wait_seconds[1d]))
```

## 채택 근거

[기능 채택 기준](../SOUL.yaml)의 네 질문에 대한 답이다.

1. **해결하는 문제**: 여러 저장소와 장비에 걸친 느린 단계, 자원 대기, 실패 추세를 한곳에서 본다.
   한 장비의 기록은 기존 `dva ci history`와 `dva ci stats`로 충분하다.
2. **기존 선언과의 연결**: 이미 남는 CI receipt를 읽고 장비 설정으로만 켠다. 프로젝트의 `dva.yml`은
   전송 대상을 정할 수 없어, 남의 저장소를 실행해도 그 저장소가 정한 곳으로 보내지 않는다.
3. **사전 확인과 결과 검증**: `--dry-run`이 대상과 표본을 먼저 보여 준다. 전송 실패는 경고로 남고
   검사 판정의 근거가 되지 않는다.
4. **외부 도구의 책임**: DVA는 시간을 보내기만 한다. 저장·보존·대시보드·알림은 저장소와 Grafana가 맡는다.

# 버전 기준

이 문서는 DVA의 현재 공개판과 개발 소스 버전을 어디서 확인하는지를 소유한다.
다른 문서는 현재 버전 번호를 직접 적지 않고 이 문서를 링크한다. CHANGELOG, 릴리스 노트,
ROADMAP의 공개 기록, USAGE.md 지원표의 제공 시점처럼 특정 시점을 기록한 버전 번호는
역사 기록이므로 바꾸지 않는다.

## 최신 안정 공개판

최신 안정 공개판은 **v0.6.0**이다(2026-12-22,
[Release](https://github.com/ScriptonBasestar/dva/releases/tag/v0.6.0)).

공개판은 GitHub Release로만 판단한다. tag는 Release보다 먼저 push되고 Release 없이 남을 수
있으므로(v0.4.0) tag만으로는 공개판이 아니며, Go의 `@latest`도 Release가 아닌 가장 높은
tag를 고른다. 설치 절차는 GitHub가 Latest로 표시한 Release를 그때그때 읽는다.

```bash
set -euo pipefail
latest_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
  https://github.com/ScriptonBasestar/dva/releases/latest)"
version="${latest_url##*/}"
echo "$version"
```

이 값은 설치하는 순간의 최신 공개판이다. 같은 바이너리를 다시 설치해야 하는 작업공간이나
자동화는 읽어 온 `version`을 기록해 고정한다.

## 개발 소스 버전

개발 소스의 버전은 문서에 적지 않는다. 정본은
[`internal/config/version.go`](../internal/config/version.go)의 `Version`이며, 빌드한
바이너리에서는 `dva version`으로 확인한다. 이 값은 [런북](52-manual-release-runbook.md)의
준비 단계에서 후보 버전으로 올리므로 공개판을 뜻하지 않는다. CHANGELOG에서 날짜는 있지만
tag와 Release가 없는 섹션은 공개되지 않은 후보다. 공개되지 않은 변경은 CHANGELOG
Unreleased와 그 후보 섹션이 기록하고, 다음 후보의 범위와 인수 기준은
[ROADMAP.md](../ROADMAP.md)가 소유한다.

## 갱신 규칙

새 Release의 `make release-postflight`가 통과한 뒤 이 문서의 "최신 안정 공개판" 한 곳만
갱신한다. 설치 절차는 Latest Release를 읽으므로 갱신하지 않는다. 다른 문서에 현재 공개판이나
개발 소스 버전을 다시 적지 않는다.

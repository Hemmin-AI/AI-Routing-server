# 서비스 개요

**상태: 기준.** 제품 목표, 범위, 기술 스택, 로드맵을 이 문서가 소유한다. 구현 세부와 변경 제안은 각 설계 문서가 맡고, 이 문서는 그것들을 링크한다.

## 제품 목표

AI-Routing-server는 여러 AI 클라이언트와 모델 제공자를 연결하는 LLM 게이트웨이다. 클라이언트는 하나의 베이스 URL과 Virtual Key로 허용된 모델을 호출하고, 운영자는 인증·사용량·예산·감사 기록을 한곳에서 관리한다.

- **개인 사용:** 제공자별 키와 엔드포인트를 여러 도구에 흩지 않고 한곳에서 관리한다.
- **기업 사용:** 조직·프로젝트 단위의 통제와 규정 준수를 제공하고, 대화 데이터를 SFT·평가에 재사용할 수 있게 한다.

개인 설치는 하나의 [Workspace](./GLOSSARY.md)로도 운영할 수 있다.

## API 표면

| 엔드포인트 | 규격 |
| --- | --- |
| `/v1/chat/completions` | Chat Completions |
| `/v1/responses` | Responses |
| `/v1/messages` | Messages |

같은 규격으로 연결할 때는 원본 페이로드를 보존하고, 다른 규격으로 연결할 때는 Canonical IR을 거쳐 변환한다. 어느 경로든 같은 실행 규칙을 거치며, 그 계약은 [프로토콜 변환 계약](./protocol-contract.md#공통-실행-모듈)이 소유한다.

## 기술 스택

| 영역 | 선택 |
| --- | --- |
| 서버 | Go, `net/http`와 `chi` |
| 관리 UI | React + TypeScript + Vite. 빌드 산출물을 `//go:embed`로 Go 바이너리에 포함 |
| 배포 | Docker Compose |
| 주 저장소 | PostgreSQL |
| 보조 저장소 | Redis. 빠른 사전 검사와 보조 조정에 사용하며 예산의 원본이 아니다([ADR 0001](./adr/0001-postgres-authoritative-budget.md)) |
| 요청 로그 | [Request Log](./GLOSSARY.md#사용량과-정산)를 `LogStore` 뒤에 둔다. 처음에는 PostgreSQL 파티션, 이후 ClickHouse 또는 S3 Parquet으로 확장 |
| 상태 | [요청과 정산 상태](./data-and-security.md#요청과-정산-상태)가 유일한 정의다 |

SQLite·인메모리 저장소 지원은 향후 과제이며 Phase 1의 인수 조건이 아니다.

## 로드맵

| 단계 | 범위 |
| --- | --- |
| Phase 1 | 같은 규격 라우팅, 세 API 사이의 프로토콜 변환, 같은 인스턴스 안의 키 풀 전환, 비용 예약·정산, 감사 메타데이터, 관리 API와 최소 설정 화면. [상세](./phase-1.md) |
| Phase 2 | 인스턴스 간·모델 간 자동 Fallback, Circuit Breaker, 관리 대시보드, Exact 캐시, SSO, OAuth 자동 갱신, Semantic 캐시, 데이터셋 Export |
| Phase 3 | PII 가드레일과 대화 데이터의 정책적 재사용 |

단계 경계의 근거는 [Phase 1 구현 범위](./phase-1.md#구현-순서)에 있고, 확정된 결정은 [ADR](./adr/)에 기록한다.

## 문서 지도

아래 순서대로 읽는다.

| 순서 | 문서 | 역할 |
| --- | --- | --- |
| 1 | [용어집](./GLOSSARY.md) | 인증 주체, 라우팅 대상, 비용과 감사 용어의 정의 |
| 2 | [Phase 1 구현 범위](./phase-1.md) | 첫 릴리스의 범위, 구현 순서, 인수 기준 |
| 3 | [프로토콜 변환 계약](./protocol-contract.md) | 공통 실행 모듈, Canonical IR, 스트림과 응답 상태 |
| 4 | [데이터·정산·보안 설계](./data-and-security.md) | 논리 ERD, 예약과 정산, 자격 증명, 감사 |
| 5 | [관리 API와 기본값](./admin-api.md) | 부트스트랩, 관리 리소스, 인증, 설정 기본값 |
| 6 | [ADR](./adr/) | 되돌리기 어려운 결정과 그 이유 |

원 기획 초안은 기준이 아니다. 현행 문서로 옮기지 않은 후속 단계 요구사항과 당시의 배경은 [이력 문서](../archive/AI-Routing-server%20프로젝트%20기획%20및%20아키텍처%20초안.md)에 보관한다.

**상태 표기:** **기준**은 원 기획에서 이어받아 유지하는 요구사항, **제안**은 검토 후 확정할 구현 선택, **미결**은 아직 결정이 필요한 항목이다. 상세 설계가 기준과 다르면 차이를 ADR이나 제안으로 명시한다.

문서 링크와 앵커, 폐기된 URL의 별칭은 `scripts/check_docs.py`가 검사한다. 실행은 `python3 scripts/check_docs.py`, URL 목록 갱신은 `--write`를 붙인다. 이름을 바꾸거나 문서를 지우면 [redirects.txt](./redirects.txt)에 이전 경로를 먼저 추가해야 한다.

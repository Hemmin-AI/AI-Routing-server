# AI-Routing-server 설계 개요

> 구현 전 단계의 설계 문서다. **확정**은 사용자와 합의한 요구사항, **제안**은 검토 후 확정할 선택, **미결**은 아직 결정이 필요한 항목이다.

## 문서 목록

| 문서 | 내용 |
| --- | --- |
| 이 문서 | 제품 정의, 구조, 프로바이더, 라우팅, 사용자, 비용, 기술 스택, 단계 |
| [기술 스택과 시스템 구성](./tech-stack-and-architecture.md) | Go + React 단일 바이너리, PostgreSQL 기본 구성, Redis·객체 스토리지 선택 확장 |
| [프로바이더 구조와 교차 라우팅](./providers-and-routing.md) | 프로바이더 3계층(어댑터·인스턴스·인증 모듈), 모델 별칭, 교차 프로토콜 변환 |
| [가입·인증과 개인 프로바이더 키(BYOK)](./auth-and-accounts.md) | 셀프 가입, 초대 링크, 도메인 제한, SSO, API Key 발급, BYOK 정책 |
| [정책 그룹과 권한](./policy-groups.md) | 단일 정책 그룹 체계, 기본 «사용자» 제한 기본값, 세부 권한 |
| [사용량 제한과 화폐 단위](./usage-and-currency.md) | 토큰·`$` 비용 제한, 사용자별 추가 부여, `$` 기준과 다국어 화폐 표시 |
| [대화 기록 정책](./conversation-logging.md) | 무엇을 언제 기록하는지, 관리자·사용자 설정, 삭제 |
| [기록 조회 화면과 접근 보안](./log-access.md) | 관리자·사용자 기록 화면, 계정 → 키 탐색, 권한 분리 |
| [약관과 고지](./legal-documents.md) | 운영자가 작성하는 이용약관·처리방침·기록 고지, 동의 기록 |

## 1. 한 줄 정의

어떤 AI 클라이언트든 하나의 BaseURL과 각자 발급받은 API Key로 어떤 프로바이더의 어떤 모델이든 호출할 수 있게 해 주고, 그 사이에서 사용자·비용·대화 기록을 관리하는 **셀프호스팅 LLM 라우터**.

## 2. 대상과 배포 형태 — 확정

- 개인 또는 회사가 **자기 환경에 직접 설치해 내부에서** 쓰는 시스템이다. 외부 고객에게 판매하는 SaaS가 아니다.
- 개인 설치와 사내 설치는 같은 제품이며, 설정만 다르다.

| 대상 | 주된 용도 |
| --- | --- |
| 개인 | 여러 프로바이더의 키를 한곳에 모으고, 어떤 도구에서든 어떤 모델이든 쓰며, 지출 상한을 건다 |
| 회사(사내) | 구성원이 각자 키를 발급받아 쓰고, 예산을 통제하고, 사용을 감독하며, 대화 기록을 쌓아 사내 에이전트 구축이나 모델 학습에 활용한다 |

**제안:** 설치 하나가 조직 하나에 대응한다(단일 테넌트). 팀·프로젝트 같은 하위 그룹은 후속 단계에서 검토한다.

## 3. 핵심 문제: 클라이언트 형식과 프로바이더 형식의 분리 — 확정

- OpenAI가 만든 Codex CLI는 OpenAI 형식으로 요청하지만, 그 요청을 **Claude**나 **Gemini**에게 보낼 수 있어야 한다.
- Anthropic이 만든 Claude Code는 Anthropic 형식으로 요청하지만, 그 요청을 **GPT**나 **Gemini**에게 보낼 수 있어야 한다.
- Google Gemini CLI나 OpenWebUI(대화·임베딩) 등 특정 클라이언트를 가리지 않고, 가능한 한 모든 클라이언트를 처음부터 지원한다.

그래서 "어떤 형식으로 들어왔는가"와 "어느 프로바이더로 나가는가"를 분리한다. 형식 쌍마다 변환기를 따로 만들면 N×M개가 필요하므로, 가운데에 **공통 내부 포맷**을 두어 N+M개로 줄인다.

```mermaid
flowchart LR
    subgraph Clients["클라이언트"]
        C1["Codex CLI"]
        C2["Claude Code"]
        C3["Gemini CLI"]
        C4["OpenWebUI / Cursor / Cline / RAG 에이전트 등"]
    end

    subgraph Ingress["입구 API"]
        I1["/v1/responses"]
        I2["/v1/messages"]
        I3["/v1beta/models/* (Gemini)"]
        I4["/v1/chat/completions · /v1/embeddings"]
    end

    subgraph Core["라우터 코어"]
        AUTH["인증: API Key"]
        POL["정책: 할당량·충전 잔액, 레이트리밋, 허용 모델"]
        ROUTE["모델 해석, 라우팅"]
        IR["공통 내부 포맷 (대화 · 도구 · 임베딩)"]
        LOG["사용량 정산, 대화 기록"]
    end

    subgraph Egress["출구 어댑터"]
        E1["OpenAI Responses · Chat · Embeddings"]
        E2["Anthropic Messages"]
        E3["Google Gemini Native · Embeddings"]
    end

    subgraph Providers["프로바이더 인스턴스"]
        P1["OpenAI 공식"]
        P2["Anthropic 공식"]
        P3["Google Gemini 공식"]
        P4["OpenRouter / 제3자 호환 서버 여러 개"]
        P5["OAuth 연결 (향후)"]
    end

    C1 --> I1
    C2 --> I2
    C3 --> I3
    C4 --> I4
    I1 & I2 & I3 & I4 --> AUTH --> POL --> ROUTE --> IR
    IR --> E1 & E2 & E3
    E1 --> P1 & P4
    E2 --> P2
    E3 --> P3
    IR -.-> LOG
```

**제안 원칙**

- 같은 형식끼리(예: Messages → Anthropic)는 원본을 최대한 그대로 통과시켜 프로바이더 전용 기능을 보존한다.
- 다른 형식끼리만 공통 포맷을 거쳐 변환한다.
- 변환할 수 없는 기능은 조용히 버리지 않고 클라이언트 형식에 맞는 에러로 거부한다.

## 4. 입구 API — 확정

대화·에이전트 호출 4대 규격과 임베딩·모델 목록 API를 모두 처음부터 설계 범위에 포함한다.

| 엔드포인트 | 형식 | 대표 클라이언트 |
| --- | --- | --- |
| `/v1/chat/completions` | OpenAI Chat Completions | OpenWebUI, Cursor, Cline, Continue, aider, LangChain 등 |
| `/v1/responses` | OpenAI Responses | Codex CLI, 최신 OpenAI SDK |
| `/v1/messages` | Anthropic Messages | Claude Code, Anthropic SDK |
| `/v1beta/models/{model}:generateContent` (`:streamGenerateContent`) | Google Gemini Native | Gemini CLI, Google GenAI SDK |
| `/v1/embeddings`, `/v1beta/models/{model}:embedContent` | OpenAI & Gemini Embeddings | OpenWebUI 지식베이스, RAG 파이프라인, 코드 인덱싱 도구 |
| `/v1/models`, `/v1beta/models` | 모델 목록(허용 모델·본인 BYOK만 노출) | 모델 선택 UI를 가진 대부분의 클라이언트 |

## 5. 프로바이더 — 확정

- 프로바이더를 **여러 개** 추가할 수 있다. 같은 형식(예: OpenAI Chat Completions 호환)으로 동작하는 제3자 프로바이더를 여러 개 등록할 수 있다.
- OpenRouter처럼 여러 모델을 중계하는 서비스도 연결할 수 있다.
- OAuth로 연결하는 프로바이더는 아직 없지만, 나중에 추가할 수 있어야 한다.

**제안:** 세 개념을 분리한다.

| 개념 | 의미 | 예시 |
| --- | --- | --- |
| 어댑터 | 어떤 API 형식으로 통신하는가 | OpenAI Chat Completions, OpenAI Responses, Anthropic Messages, Google Gemini Native, Embeddings |
| 프로바이더 인스턴스 | 실제 접속 대상. BaseURL, 인증 방식, 자격 증명 | OpenAI 공식, 사내 vLLM 서버 A, OpenRouter |
| 업스트림 모델 | 인스턴스가 제공하는 실제 모델 ID | `gpt-5`, `claude-sonnet-4-5`, `anthropic/claude-sonnet-4-5` |

- 인증 방식은 교체 가능한 구성 요소로 둔다: API Key, OAuth(토큰 발급과 자동 갱신), 커스텀 헤더.
- 인스턴스 하나에 자격 증명을 여러 개 넣어 분산하거나, 429 응답 시 다른 자격 증명으로 바꿔 쓸 수 있다.

## 6. 모델 카탈로그와 라우팅 — 제안

사용자가 호출하는 이름(가상 모델)과 실제 모델을 분리한다.

```text
호출 이름          →  실제 대상 (우선순위 순)
"claude-sonnet"    →  Anthropic 공식 / claude-sonnet-4-5
                      실패 시 OpenRouter / anthropic/claude-sonnet-4-5
"gpt-5"            →  OpenAI 공식 / gpt-5
"company-llm"      →  사내 vLLM A, 사내 vLLM B (부하 분산)
```

- 상세 설계(3계층 분리, 모델 별칭 및 Claude Code `[1m]` 접미사 자동 처리, 직통 경로와 공통 포맷 교차 변환, 키 풀·Fallback)는 [프로바이더 구조와 교차 라우팅](./providers-and-routing.md)에서 다룬다.

## 7. 사용자, 가입 제어, API Key, BYOK — 확정

- 사용자는 시스템에 가입되어 있어야 한다. 관리자는 셀프 가입 허용 여부뿐 아니라 사내 설치를 위한 **초대 링크, 이메일 도메인 제한, SSO(OIDC/OAuth 2.0), SAML, SMTP 메일 서버 연동**을 각각 활성화하고 설정해 바로 사용할 수 있다.
- 모든 신규 가입자에게는 기본으로 **«사용자»** 권한 그룹이 적용되며, 초기 기본값은 **사용 한도 0(채팅 제한)**이어서 가입 직후에는 모델을 호출할 수 없다. 관리자가 기본 «사용자» 그룹 설정을 바꾸거나 해당 사용자에게 토큰/`$`를 넣어주어야 호출할 수 있다([정책 그룹과 권한](./policy-groups.md)).
- 가입한 사용자는 **본인의 라우터 API Key를 직접 발급**받아 클라이언트에 설정해 사용한다.
- 사용자가 본인 개인 프로바이더 키를 등록해 쓰는 **BYOK** 기능도 지원하며, **허용 여부는 관리자가 설정**한다.
- 상세 내용은 [가입·인증과 개인 프로바이더 키(BYOK)](./auth-and-accounts.md)에서 다룬다.

## 8. 사용량·비용 제한과 화폐 — 확정

- 시스템의 기본 책정 화폐는 **`$` (USD)**이며, 다른 나라 화폐 단위(예: `₩`, `¥`, `€`)로도 표시하도록 설정할 수 있다.
- 각 권한 그룹마다 사용량을 **토큰**으로 제한할지 **비용(`$`)**으로 제한할지 선택할 수 있다.
- 관리자는 각 사용자마다 개별적으로 **토큰을 주거나 `$` 비용을 넣어주어** 추가로 더 사용할 수 있게 할 수 있다.
- 상세 규칙과 정산 흐름은 [사용량 제한과 화폐 단위](./usage-and-currency.md)에서 다룬다.

## 9. 대화 기록 — 확정

- 관리자와 사용자가 기록 여부와 삭제 권한을 정하는 방식: [대화 기록 정책](./conversation-logging.md)
- 관리자 화면과 사용자 화면의 분리, 계정 → 키 단위 조회, 보안: [기록 조회 화면과 접근 보안](./log-access.md)
- 소프트 삭제 등 데이터 처리 방식을 알리는 약관: [약관과 고지](./legal-documents.md)

비용·사용량 같은 메타데이터와 대화 본문은 분리해서 다룬다.

## 10. 기술 스택과 배포 구성 — 확정

- **백엔드:** Go (Golang)
- **웹 화면 (관리자·사용자):** React + TypeScript + Vite + **Tailwind CSS + shadcn/ui** (빌드 후 Go 실행 파일 하나에 내장해 별도 프론트 서버 없이 서빙, 글로벌 오픈소스 활용을 위한 **다국어 `i18n`** 지원)
- **데이터베이스·설치:** PostgreSQL 기본 (`Docker Compose` 한 줄 설치로 서버 + PostgreSQL 구성), 대규모 사내 환경에서만 Redis·객체 스토리지(S3 호환)를 선택 추가
- **웹 기반 설정 원칙:** 관리자가 켜고 끄거나 조정할 수 있는 모든 운영 설정은 **설정 파일을 건드리지 않고 관리자 웹 페이지에서 모두 설정·즉시 반영**할 수 있다.
- 상세 구성은 [기술 스택과 시스템 구성](./tech-stack-and-architecture.md)에서 다룬다.

## 11. 기술적 난점

| 영역 | 어려움 |
| --- | --- |
| 스트리밍(SSE) | 세 형식의 이벤트 구조가 모두 달라 실시간으로 변환해야 한다 |
| 도구 호출 | 호출 ID 연결, 병렬 호출, 결과 전달 형식이 형식마다 다르다. 코딩 에이전트에서 가장 중요하다 |
| 추론 블록 | Anthropic의 thinking과 OpenAI의 reasoning이 1:1로 대응하지 않는다 |
| Responses API 상태 | `previous_response_id`로 이전 응답을 참조하므로 라우터가 대화 상태를 저장해야 한다 |
| 클라이언트 전용 기능 | Claude Code의 `[1m]` 모델명 접미사·토큰 카운트 엔드포인트, 프롬프트 캐시 지시, 클라이언트 전용 도구 타입 등 |
| 이미지·파일 입력 | 형식마다 인코딩 방식이 다르다 |
| 에러 형식 | 클라이언트의 재시도 로직이 자기 형식의 에러 응답에 의존한다 |

같은 형식의 패스스루는 비교적 쉽고, 교차 형식 변환이 난이도의 대부분을 차지한다.

## 12. 단계 — 제안

| 단계 | 범위 |
| --- | --- |
| 1 | Go + React(`Tailwind + shadcn/ui`, `i18n`) + PostgreSQL 기본 골격, 입구 4대 규격(OpenAI Chat·Responses, Anthropic Messages, Google Gemini) + 임베딩, 다중 프로바이더 인스턴스 등록(API Key 인증), 같은 형식 직통 패스스루, 최초 가입자 자동 관리자·이후 가입자 `사용자`(초기 한도 0)·라우터 키 발급, 메타데이터 기록, 토큰(단순 합계)/`$` 할당량(관리자 시간대·주기 설정)과 충전형 잔액 |
| 2 | OpenAI·Anthropic·Gemini·임베딩 간 교차 형식 실시간 변환(스트리밍·도구 호출·`previous_response_id`), 모델 별칭과 미지원 기능 정책, 대화 본문 기록 정책(정책 그룹별 ①~⑥·가입 후 온보딩 선택), 민감정보 마스킹·보관 기간 설정, 약관 작성·동의(`i18n` 템플릿) |
| 3 | 정책 그룹 세부 관리(전체/지정 그룹 기록 열람 권한 분리), 관리자·사용자 기록 조회 화면(계정 → 키 탐색, 소모 토큰·비용 표시, 소프트 삭제·관리자 영구 삭제, 2FA, 포트 분리), 학습·평가용 데이터셋 내보내기, 키 풀과 프로바이더 Fallback, BYOK, 초대 링크·도메인 제한·SMTP·SSO·SAML 웹 설정 |
| 4 | OAuth 프로바이더 모듈, Redis·객체 스토리지 확장 어댑터 |

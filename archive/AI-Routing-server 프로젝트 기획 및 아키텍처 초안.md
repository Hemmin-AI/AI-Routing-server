# **AI-Routing-server 프로젝트 기획 및 아키텍처 초안**

> **대체됨.** 이 문서는 이력 보존용이며 기준이 아니다. 현행 기준과 설계는 [서비스 개요](../docs/overview.md)에서 시작한다. 여기 남은 요구사항 중 Phase 1에 필요한 것은 현행 문서로 옮겼고, 나머지는 후속 단계 검토용으로 보관한다.

**저장소:** [Hemmin-AI/AI-Routing-server](https://github.com/Hemmin-AI/AI-Routing-server)  
**문서 상태:** 초안 (Draft v0.4) — 기술 스택 최종 확정(Go \+ React/Vite 단일 바이너리 임베딩 \+ PostgreSQL \+ Redis) 반영

# **1\. 프로젝트 개요**

## **1.1 프로젝트 정의**

AI-Routing-server는 모든 AI 클라이언트(CLI, 코딩 에이전트, WebUI, 커스텀 앱)와 다양한 LLM 모델 제공자(Provider)를 프로토콜 제약 없이 자유롭게 교차 연결하면서, 조직 및 개인 단위의 비용 통제, 사용 감독(거버넌스), 대화 데이터 자산화를 중앙에서 처리하는 유니버설 LLM 게이트웨이 플랫폼입니다.

## **1.2 대상 사용자 및 핵심 활용 시나리오**

* **개인 사용자**  
  * 단일 라우터에 여러 모델 제공자 API 키를 등록하여 중앙 관리  
  * 하나의 통합 엔드포인트(BaseURL)와 가상 API Key로 다양한 AI 클라이언트(Codex CLI, Claude Code, OpenWebUI 등)에서 원하는 모델을 자유롭게 호출 및 비용 통제  
* **기업 및 사내 조직**  
  * **거버넌스 & 리소스 제어:** 구성원·팀·프로젝트별 가상 API Key 발급 및 세부 예산·호출량 통제  
  * **보안 & 컴플라이언스:** 사내 AI 사용 이력 및 대화 내용 전체 로깅을 통한 정책 준수 감사  
  * **데이터 자산화:** 축적된 에이전트 대화 로그를 기반으로 사내 전용 에이전트 구축, 모델 파인튜닝(SFT), 평가(Eval) 데이터셋 생성

# **2\. 핵심 요구사항**

## **2.1 멀티 프로바이더 연동 (Provider Management)**

* **초기 지원 규격:** OpenAI API(`/v1/chat/completions`, `/v1/responses`), Anthropic API(`/v1/messages`)  
* **다중 프로바이더 인스턴스 동적 등록:** 고정된 단일 제공자 구조가 아니라, 동일한 OpenAI 호환 Completions 규격을 사용하는 제3자 프로바이더(사내 추론 서버, vLLM, Ollama, DeepSeek, Groq 등)를 원하는 만큼 독립된 인스턴스로 추가 가능 (인스턴스별 `BaseURL`, 커스텀 헤더, 단가표, 모델 목록 개별 관리)  
* **메타 프로바이더(Aggregator) 지원:** OpenRouter처럼 단일 엔드포인트로 다수 벤더의 모델을 중계하는 프로바이더 연결 및 벤더 프리픽스 모델 ID·전용 헤더(`HTTP-Referer`, `X-Title` 등) 지원  
* **인증 방식 추상화 및 OAuth 확장성:** 기본 API Key 인증 외에도 향후 OAuth 2.0 기반 모델 제공자가 등장할 경우를 대비해, 프로토콜 어댑터와 인증 계층을 분리하고 OAuth 연결을 플러그인 형태로 확장할 수 있도록 설계  
* **운영 안정성 및 다중 키 풀링:** 단일 프로바이더 인스턴스에 여러 개의 API 키(Credential Pool)를 등록 가능하며, 키 선택 정책(세션 고정 Sticky, 라운드로빈, 가중치/최소사용, Smart Hybrid 등)을 워크스페이스·인스턴스별로 설정 가능. 장애 시 자동 Fallback 및 지능형 로드밸런싱 지원

## **2.2 범용 클라이언트 호환 및 크로스 프로토콜 변환 (Universal Cross-Protocol Routing)**

* **클라이언트 독립성:** Codex CLI, Claude Code, OpenWebUI 및 일반 SDK/에이전트 전반 지원  
* **이기종 모델 교차 호출:**  
  * 예: OpenAI Codex CLI(OpenAI Responses 규격)에서 Anthropic Claude 모델 호출  
  * 예: Anthropic Claude Code(Anthropic Messages 규격)에서 OpenAI ChatGPT/GPT 모델 호출  
* **자동 프로토콜 정규화:** 라우터 내부에서 요청·응답·스트리밍·도구 호출(Tool Use) 규격을 실시간 상호 변환

## **2.3 사용자 관리 및 비용·트래픽 통제**

* **통합 인증:** 가상 API Key 발급 체계 및 단일 BaseURL 제공  
* **멀티 테넌시 & RBAC:** 개인용 단일 Admin 모드와 기업용 멀티 테넌시(조직/프로젝트) 권한 관리 모드 동시 지원  
* **한도 집행:** 사용자 및 키 단위 일간/월간 비용 상한(Hard/Soft Limit) 및 Rate Limit(RPM/TPM) 적용  
* **유연한 과금 정책 및 계정별 커스터마이징:** 가입 시 기본 적용되는 시스템 기본 정책(Default Signup Policy)을 설정할 수 있으며, 계정별로 과금 모드(선불 크레딧/요금제, 사내 예산 할당 등)를 선택하거나 관리자가 개별 계정의 정책(한도, 마진 배수, 허용 모델, 리셋 주기 등)을 수정·오버라이드 가능  
* **에이전트 다중 동시 요청 대응:** 한 사용자가 3\~4개 이상의 에이전트를 병렬 실행해 단시간에 다수의 요청이 몰리는 버스트(Burst) 상황에서도 잔액 초과(Race Condition)나 병목 없이 안정적으로 처리  
* **정밀 모델 단가표 관리:** 시점별 버전 관리가 가능한 모델 단가표 및 인스턴스별 커스텀 단가 오버라이드 지원

## **2.4 전수 로깅, 사용 감독 및 데이터 자산화**

* **상세 감사 로그:** 요청/응답 전문, 시스템 프롬프트, 도구 정의 및 실행 이력, 메타데이터(User-Agent, 클라이언트, 모델, 응답 시간) 비동기 저장  
* **정밀 과금 정산:** 프로바이더별 세부 토큰(입력, 출력, Prompt Caching 생성/읽기, Reasoning/Thinking 토큰) 집계  
* **가드레일:** 프롬프트 내 민감정보(PII), 사내 기밀, API 키 유출 탐지·마스킹·차단 및 실시간 관리자 알림  
* **데이터셋 추출:** 누적 로그의 필터링 및 SFT/Eval 전용 JSONL 포맷 Export 파이프라인

## **2.5 캐싱 및 장애 복구 요구사항**

* **3가지 캐시 옵션 선택 제공:** 프로바이더 프롬프트 캐시, 라우터 레벨 Exact 캐시, 라우터 레벨 Semantic 캐시를 각각 독립된 선택 옵션으로 제공하여 키 라운드로빈 시 발생할 수 있는 캐시 히트율 저하를 보완  
* **자동 Fallback 우선순위 체계:** 에러 유형 분류와 다단계 Fallback 체인, 서킷 브레이커를 통한 무중단 서비스 보장

# **3\. 시스템 아키텍처**

## **3.1 4계층 아키텍처**

| 계층 | 역할 | 핵심 기능 |
| :---- | :---- | :---- |
| **1\. Client Ingress** | 외부 클라이언트 및 에이전트 진입점 | 가상 API Key 인증, OpenAI(`/v1/chat/completions`, `/v1/responses`) 및 Anthropic(`/v1/messages`) 엔드포인트 수신 |
| **2\. Control & Routing** | 트래픽 제어 및 거버넌스 정책 집행 | 유저/조직(RBAC) 검증, 모델 레지스트리 및 별칭 매핑, Fallback/로드밸런싱, Rate Limit(RPM/TPM), 예산 상한 차단 |
| **3\. Audit & Data Pipeline** | 로깅, 모니터링, 데이터 축적 | 요청/응답 전문 비동기 저장, 토큰 정밀 과금, PII/기밀 필터링 및 보안 감사, 학습/평가용 데이터셋 Export |
| **4\. Provider Adapter** | 업스트림 LLM 연동 및 직렬화 | 프로바이더 인스턴스 동적 관리(OpenAI, Anthropic, 제3자 OpenAI 호환, OpenRouter 등), Auth Strategy(API Key / 향후 OAuth 2.0) 추상화, 네트워크 I/O 및 프로토콜 직렬화/역직렬화 |

## **3.2 표준 중간 표현(Canonical IR) 기반 프로토콜 브릿지**

클라이언트 프로토콜과 업스트림 프로바이더 간 N×M 직접 변환 복잡도를 해소하기 위해 내부 **Canonical IR** 파이프라인을 구축합니다.

* **Ingress Adapter (수신 변환기):** 입력 프로토콜(`/v1/messages`, `/v1/responses`, `/v1/chat/completions`)을 단일 표준 Request(IR)로 변환  
* **Core Engine (라우팅·통제·로깅):** 인증, 예산 제어, 가드레일, 대화 로깅을 프로토콜과 무관하게 IR 기준으로 표준 집행  
* **Egress Adapter (송신 변환기):** 타겟 프로바이더 API 규격에 맞춰 IR을 직렬화하여 호출  
* **Stream State Machine (응답 역변환기):** 업스트림 SSE 이벤트를 정규화된 IR 스트림으로 처리한 뒤 요청 클라이언트 규격으로 재구성 전송  
* **Fast-Path 최적화:** 클라이언트 요청 규격과 타겟 프로바이더 규격이 일치하는 경우(예: Claude Code → Claude) 변환 손실 방지를 위해 패스스루(Pass-through) 경로를 적용하고, 이종 간 호출 시에만 IR 변환을 수행

## **3.3 가상 모델 레지스트리 및 별칭(Aliasing) 설계**

* **명시적 라우팅:** `openai/gpt-5`, `anthropic/claude-sonnet-4` 포맷으로 호출 시 타겟 프로바이더 자동 판별  
* **별칭 리다이렉션:** 클라이언트 하드코딩 모델명(`claude-sonnet-4`)이나 표준 사내 가상 모델명(`company-coder-default`)을 백엔드 실제 모델로 유연하게 교체  
* **Capability 메타데이터:** 모델별 Vision, Tool Use, Reasoning, Context Window, Prompt Caching 지원 여부를 검증하여 비정상 요청 사전 차단 및 안전한 폴백 유도

## **3.4 프로바이더 인스턴스 및 인증(Auth) 플러그인 아키텍처**

* **프로토콜(Adapter)과 프로바이더 인스턴스(Instance)의 분리:**  
  * `Protocol Adapter`: 통신 규격(`openai-chat`, `openai-responses`, `anthropic-messages` 등)만 책임  
  * `Provider Instance`: 실제 연결 대상(예: `openai-prod`, `openrouter-main`, `custom-vllm-01`, `thirdparty-provider-a`)으로 `BaseURL`, 커스텀 헤더, 스펙 호환성 프로파일(Capability/Quirks), 연결된 인증 정보, 제공 모델 목록을 독립적으로 보유  
* **인증 계층(Auth Strategy) 추상화:**  
  * `APIKeyAuth`: Bearer 토큰 또는 커스텀 헤더(`x-api-key` 등) 주입  
  * `OAuth2Auth` (확장 예약 인터페이스): Access/Refresh Token 암호화 저장, 만료 전 자동 갱신(Auto-Refresh), 동시 요청 시 중복 토큰 갱신을 막는 Single-flight / 분산 락 구조 고려  
  * `None / CustomHeaderAuth`: 인증이 불필요한 로컬 모델 서버나 사내 커스텀 헤더 인증 대응  
* **제3자 OpenAI 호환 프로바이더의 스펙 파편화(Quirks) 대응:** OpenAI 호환을 표방하더라도 프로바이더마다 `developer` role 미지원, `stream_options.include_usage` 미지원, Tool Call 제약 등 차이가 존재하므로, 프로바이더 인스턴스별 기능 플래그(Capability/Quirk Profile)를 두어 Egress 변환 시 안전하게 호환 처리

## **3.5 다중 키 풀링·세션 정책 및 3계층 캐싱 아키텍처**

* **프로바이더별 다중 키 풀(Credential Pool) 및 선택 전략:**  
  * `Session Sticky (Cache Affinity)`: 세션 ID 또는 시스템 프롬프트 해시 기반으로 일정 TTL 동안 동일 키·인스턴스에 고정 라우팅하여 프로바이더 프롬프트 캐시 히트율 극대화  
  * `Round-Robin`: 등록된 다중 키에 요청을 순환 분배 (Rate Limit 분산 용도)  
  * `Weighted / Least-Used`: 키별 티어·한도 차이에 따른 가중치 분배 또는 현재 동시 요청 수가 가장 적은 키 선택  
  * `Smart Hybrid (추천 기본값)`: 기본적으로 Session Sticky를 유지하되, 해당 키가 Rate Limit(429) 또는 동시성 임계치에 도달하면 즉시 풀 내 다른 키로 우회  
* **3가지 독립 선택형 캐시 계층 (워크스페이스·키 단위 On/Off 설정):**  
  * **1\. 프로바이더 프롬프트 캐시 (KV Prefix Cache):** Anthropic `cache_control` 매핑 및 OpenAI 자동 프리픽스 캐싱 최적화. 키 라운드로빈 사용 시 캐시 효율이 떨어지는 트레이드오프를 인지하고, 필요시 Smart Hybrid 또는 라우터 레벨 캐시로 보완  
  * **2\. 라우터 레벨 Exact 캐시:** 요청 모델·파라미터·프롬프트 해시가 100% 일치(`temperature=0` 등)할 때 Redis에서 즉시 응답 반환  
  * **3\. 라우터 레벨 Semantic 캐시 (Opt-in):** 입력 임베딩 벡터의 코사인 유사도(예: 0.95 이상) 기반으로 유사 질의 응답 재사용. 도구 호출(`tools`)이 포함된 코딩 에이전트 트래픽에서는 오작동 방지를 위해 기본 비활성화하고 사내 FAQ·단순 Q\&A 용도로 선택 적용

## **3.6 유연한 계정 과금 정책, 모델 단가표 및 동시성 제어**

* **가입 기본 정책 및 계정별 오버라이드:**  
  * **Default Signup Policy:** 신규 계정 생성 시 자동 부여되는 기본 과금 모드, 초기 크레딧/예산, 허용 모델, Rate Limit 템플릿 설정  
  * **Per-Account Policy Override:** 계정별 정책 선택 및 관리자 실시간 수정 지원 (선불 크레딧/마진 배수 적용 모드 vs 사내 월간 할당/자동 리셋/Hard·Soft Limit 모드 통합 지원, Soft Limit 초과 시 저비용 모델 자동 다운그레이드 옵션)  
* **고동시성 대응 복식부기 원장 (Pre-auth \+ Post-settlement):** 다수의 에이전트 병렬 실행(동시 요청 버스트) 시 잔액이 마이너스로 돌파하는 Race Condition을 방지하기 위해, 요청 진입 시 Redis 원자적 연산으로 예상 비용을 임시 예약(Hold)하고, 스트림 완료 후 실제 토큰 사용량으로 최종 정산(Settle)하여 차액 반환 및 불변 원장(Credit Ledger) 기록  
* **버전 관리형 모델 단가표 (Pricing Table):**  
  * 입력/출력/Prompt Cache(생성·읽기)/Reasoning/멀티모달 단가를 분리 관리  
  * `effective_from` 타임스탬프 기반 스냅샷 버전 관리로 과거 정산 내역의 무결성 유지  
  * 프로바이더 인스턴스별 커스텀 단가 오버라이드 및 OpenRouter 등 메타 프로바이더 실시간 단가 동기화 지원

## **3.7 모델 장애 시 자동 Fallback 우선순위 규칙**

* **에러 분류 (Error Taxonomy):**  
  * **Fallback 발동 대상:** `429`(Rate Limit/업스트림 잔액 부족), `500/502/503/529`(서버 과부하), 네트워크 연결 실패, 첫 토큰 타임아웃(TTFT 초과)  
  * **Fallback 제외 (즉시 반환):** `400`(요청 문법 오류), `401/403`(가상 키 권한 오류), 가드레일 정책 차단 (단, 컨텍스트 길이 초과 에러는 옵션 설정 시 더 큰 Context Window 모델로 우회 가능)  
* **3단계 Fallback 체인 (품질 변화 최소화 순):**  
  * **Tier 1 (Same Instance, Next Key):** 동일 프로바이더 인스턴스 내 예비 API 키로 전환  
  * **Tier 2 (Same Model, Different Instance):** 타 프로바이더 인스턴스의 동일 모델로 우회 (예: OpenAI 직접 연동 → OpenRouter 또는 사내 프록시의 동일 모델)  
  * **Tier 3 (Cross-Model Fallback):** Canonical IR 변환을 통해 대체 모델로 자동 전환 (예: `claude-sonnet-4` → `openai/gpt-5`)  
* **스트리밍 중 장애 원칙:** 첫 SSE 청크가 클라이언트에 전달되기 전까지만 투명하게 Fallback을 수행하며, 스트리밍이 이미 시작된 뒤 중단되면 표준 에러 이벤트를 반환하고 안전하게 종료  
* **Circuit Breaker & 평시 라우팅 전략:** 연속 실패 키·인스턴스의 자동 격리(Open → Half-Open → Closed) 및 모델 그룹별 `Priority`, `Weighted`, `Lowest-Latency`, `Lowest-Cost` 전략 선택

## **3.8 3구간 인증(Auth) 아키텍처**

* **Client → Router:** 가상 API Key(해시 저장, 키별 허용 모델·IP 제한·만료일) 및 브라우저 호출용 단기 Ephemeral JWT(선택)  
* **User/Admin → Dashboard:** 개인 모드 로컬 인증(이메일/PW·Passkey) 및 기업 모드 SSO(OIDC, SAML 2.0) 그룹 기반 RBAC 자동 매핑  
* **Router → Upstream:** `Auth Strategy` 플러그인 인터페이스로 `APIKeyAuth`, `CustomHeader/None`, `OAuth2Auth`(확장 예약), 클라우드 IAM(Bedrock/Vertex/Azure) 통합 지원

# **4\. 핵심 기술 난제 및 해결 전략**

## **4.1 크로스 프로토콜 변환 5대 기술 장벽**

| 기술 영역 | 주요 충돌 지점 | 라우터 내부 처리 전략 |
| :---- | :---- | :---- |
| **Tool Use / 함수 호출** | Anthropic은 `content` 내 `tool_use`/`tool_result` 블록 사용, OpenAI는 `tool_calls` \+ `role: tool`(Responses API는 `function_call`) 채택. ID 제약 상이 | IR 레벨에서 도구 호출을 표준 이벤트로 추상화하고, 프로바이더 간 ID 규격 불일치는 매핑 테이블을 운영해 치환/복원 |
| **SSE 스트리밍 구조** | OpenAI의 단순 청크 방식 대비 Anthropic은 엄격한 블록 수명주기(`message_start` → `content_block_start` 등) 요구 | 스트림 상태 머신(State Machine)을 배치하여 블록 인덱스, JSON 누적 버퍼, 종료 시 Usage 이벤트를 클라이언트 사양으로 정밀 합성 |
| **Reasoning / Thinking** | Claude Code의 `thinking` 블록 및 서명(`signature`) 검증 요구 vs OpenAI의 `reasoning_effort` 및 전용 블록 | 제어 파라미터 상호 매핑(`budget_tokens` ↔ `reasoning_effort`). 타 프로바이더 미지원 서명 및 전용 필드는 안전 제거(Sanitize) |
| **전용 파라미터·헤더** | `cache_control`, `anthropic-beta` 등 특정 프로바이더 전용 필드 전달 시 `400 Bad Request` 유발 | Egress 단계에서 비호환 필드 스트리핑 및 시스템 프롬프트 배치 재조정(`system` 필드 ↔ `developer` 메시지) |
| **Responses API 상태 관리** | Codex CLI의 `previous_response_id` 기반 상태 참조 시 Stateless 타겟 API에서 컨텍스트 손실 발생 | 라우터 대화 로그 저장소에서 직전 턴 컨텍스트를 역추적/복원하여 타겟 API에 완전한 전체 메시지 배열로 재구성 전달 |

## **4.2 무지연 스트리밍 로깅 및 정밀 과금**

* SSE 스트림 응답 시 메모리 버퍼 복제(Tee)를 활용하여 클라이언트 지연 시간(TTFT) 증가를 차단하고, 스트림 종료 시 비동기 워커 큐를 통해 DB에 영속화  
* 기본 입출력 토큰 외에 Prompt Caching(`cache_creation`, `cache_read`) 및 Reasoning 토큰을 분리 계량하여 실제 프로바이더 인보이스와의 오차 제거

## **4.3 배포 유연성 및 아키텍처 확장성**

* Go 단일 정적 바이너리(`//go:embed`로 관리 대시보드 정적 파일 내장) 및 Docker Compose 구성을 통해 별도 프론트엔드 런타임(Node.js 등) 없이 개인 사용자와 사내 환경 모두에서 즉각적이고 가볍게 실행 가능  
* Storage 및 Cache/Lock 계층을 인터페이스로 추상화하여, 기본은 PostgreSQL \+ Redis로 운영하되 향후 필요시 초경량 로컬 모드(SQLite \+ 인메모리) 확장 여지 확보  
* 멀티 테넌시(Workspace) 기반 구조를 채택하여 개인 환경에서는 단일 Admin으로 축소 동작하고, 사내 환경에서는 RBAC 기반 조직 단위로 확장 운영

# **5\. 단계별 개발 로드맵**

## **Phase 1 — 코어 프록시 및 크로스 프로토콜 MVP**

* 프로토콜 어댑터와 프로바이더 인스턴스 분리 구조, 복수의 제3자 OpenAI 호환 API·OpenRouter 동적 등록, 다중 API 키 풀 및 키 선택 정책(Sticky/Round-Robin/Smart Hybrid), Auth Strategy 추상화(1차 API Key/Custom Header 구현), 버전 관리형 단가표 및 가상 모델 레지스트리/별칭 기초 구현  
* 가상 API Key 인증 및 엔드포인트(`/v1/chat/completions`, `/v1/responses`, `/v1/messages`) 개방  
* Fast-Path 패스스루 및 Canonical IR 변환 파이프라인(텍스트, 스트리밍, Tool Use, `previous_response_id` 복원) 구현  
* 무지연 비동기 대화 로깅, Redis 기반 Pre-auth/Post-settlement 동시성 과금 원장 기초 및 세부 토큰 기반 정산 로직 구축

## **Phase 2 — 사용자 통제 및 관리 대시보드**

* 가입 기본 정책(Default Signup Policy) 및 계정별 정책 오버라이드 관리 UI, 유저/팀 단위 일간·월간 예산 제한 및 Rate Limit(RPM/TPM) 차단 엔진  
* 실시간 사용량, 비용, 지연 시간, 에러율 모니터링 및 대화 로그 탐색 대시보드 UI  
* 모델 별칭 동적 설정, 3단계 자동 Fallback 체인 \+ Circuit Breaker 장애 대응 체계 및 라우터 레벨 Exact 캐시 구현

## **Phase 3 — 사내 거버넌스 및 데이터 파이프라인**

* 입출력 PII 마스킹, 기밀 데이터 유출 탐지 가드레일 및 보안 감사 알림  
* 수집된 에이전트 대화 로그 필터링, 대용량 로그 스토리지(`LogStore` 인터페이스 기반 ClickHouse/S3 Parquet 확장) 및 LLM 파인튜닝(SFT)/평가(Eval)용 JSONL Export 지원  
* 사내 SSO/OIDC 인증 연동, 라우터 레벨 Semantic 캐시(Opt-in), 오픈소스 LLM(Gemini, Ollama, vLLM) 어댑터 확장 및 OAuth 2.0 기반 프로바이더 인증·토큰 자동 갱신 파이프라인 구현

# **6\. 기술 스택 현황 및 추후 결정 사항**

* **확정된 기술 스택:**  
  * **백엔드 코어:** Go (`net/http` / `chi`) — Goroutine 기반 고동시성 SSE 스트리밍 처리, 빠른 빌드 및 LLM 프로토콜 변화 대응, 단일 정적 바이너리 배포  
  * **관리 대시보드:** React \+ TypeScript \+ Vite (경량 SPA) — 정적 빌드 후 Go 바이너리에 `//go:embed`로 내장하여 별도 Node.js 서버 프로세스 제거(추가 런타임 메모리 0 MB)  
  * **메인 트랜잭션 DB:** PostgreSQL (사용자/키/정책/단가표 원장 및 JSONB 대화 로그, 향후 `pgvector` 연계 가능)  
  * **캐시 · 분산 락 · 고속 큐:** Redis (Pre-auth 홀드, Rate Limit, Exact 캐시, OAuth 토큰 갱신 분산 락, 비동기 로그 버퍼)  
  * **대용량 로그 확장 파이프라인:** 초기 PostgreSQL 월별 파티셔닝 운영 후, 트래픽 증가 시 `LogStore` 추상화 인터페이스를 통해 ClickHouse 또는 S3(Parquet)로 확장  
  * **초경량 확장 여지:** Storage·Cache 인터페이스 분리를 통해 향후 외부 DB 없는 단일 파일 실행 모드(SQLite \+ 인메모리) 대응 가능 구조 유지  
* **후속 설계 및 결정 과제:**  
* **Canonical IR 세부 스키마 수립:** 멀티모달 블록, Tool Call/Result, Reasoning 블록 규격화 및 표준 에러 코드 정의  
* **데이터베이스 ERD 모델링:** Workspace, User, AccountPolicy, VirtualKey, ProviderInstance, CredentialPool, AuthCredential(API Key / OAuth2), PricingTable, CreditLedger, ModelRegistry, RequestLog 구조화  
* **보안 및 키 관리 아키텍처:** 프로바이더 API Key 암호화(KMS/Envelope Encryption), OAuth Refresh Token 암호화 및 갱신 락 전략, 로그 마스킹 적용 시점(Ingest 시점 vs Read 시점), 감사 로그 무결성 검증 방안  
* **호환성 검증 테스트 매트릭스:** Phase 1 타겟 조합(Claude Code ↔ GPT 계열, Codex CLI ↔ Claude 계열, OpenWebUI ↔ 양측)에 대한 기능/성능 테스트 베드 구축


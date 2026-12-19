# 프로바이더 구조와 교차 라우팅

> **확정**은 사용자와 합의한 요구사항, **제안**은 검토 후 확정할 선택, **미결**은 아직 결정이 필요한 항목이다.

## 1. 목표 — 확정

- 입구 클라이언트가 사용하는 API 형식과 뒤쪽 모델 프로바이더의 API 형식이 달라도 서로 호출할 수 있어야 한다. **OpenAI(Responses·Chat Completions), Anthropic(Messages), Google Gemini 네이티브 형식, 임베딩(`/v1/embeddings`·`:embedContent`)을 모두 처음부터 아키텍처에 포함한다.**
  - 예: OpenAI 형식(Responses API)을 쓰는 **Codex CLI**에서 **Claude**나 **Gemini** 호출
  - 예: Anthropic 형식(Messages API)을 쓰는 **Claude Code**에서 **ChatGPT**나 **Gemini** 호출
  - 예: Gemini 고유 형식을 쓰는 **Gemini CLI / Google GenAI SDK**에서 **Claude**나 **ChatGPT** 호출
  - 예: **OpenWebUI**, Cursor, Cline, 자체 에이전트·RAG 파이프라인에서 대화와 **임베딩** 모두 호출
- 여러 프로바이더를 자유롭게 추가할 수 있어야 한다(OpenAI 공식, Anthropic 공식, Google Gemini 공식, OpenRouter, OpenAI 호환 제3자 서버 여러 개 등).
- 현재는 없더라도 향후 **OAuth 방식**으로 연결하는 프로바이더를 추가할 수 있는 구조여야 한다.

## 2. 프로바이더 3계층 분리 — 제안

새로운 제3자 서버나 OAuth 연결을 코드 수정 없이(또는 인증 모듈만 추가해) 붙일 수 있도록 세 개념을 분리한다.

```mermaid
flowchart LR
    AD["1. 통신 어댑터: OpenAI Responses·Chat / Anthropic Messages / Google Gemini / Embeddings"] --> PI["2. 프로바이더 인스턴스: OpenAI / Anthropic / Gemini / OpenRouter / 사내 서버"]
    CRED["인증 모듈: API Key 풀 / OAuth 토큰 / 커스텀 헤더"] --> PI
    PI --> UM["3. 업스트림 모델: gpt-5, claude-sonnet-4-5, gemini-2.5-pro, text-embedding 등"]
```

| 계층 | 역할 | 왜 분리하는가 |
| --- | --- | --- |
| **통신 어댑터** | 요청·응답 JSON과 SSE 스트리밍 규격을 읽고 쓰는 변환기 | 같은 `OpenAI Chat Completions` 어댑터 하나로 OpenRouter, vLLM, Ollama, Groq 등 수십 개 서버를 모두 지원할 수 있다 |
| **프로바이더 인스턴스** | 실제 접속 주소(`BaseURL`), 사용할 어댑터, 인증 정보, 커스텀 헤더 묶음 | 같은 어댑터를 쓰는 제3자 서버를 개수 제한 없이 등록할 수 있다 |
| **인증 모듈** | 요청을 보낼 때 자격 증명을 붙이고 갱신하는 방식 | 지금은 `API Key`(단일 키 및 다중 키 풀)와 `인증 없음`(사내 내부 서버)을 쓰고, 나중에 **`OAuth` 모듈**(토큰 발급·만료 전 자동 갱신)만 끼워 넣을 수 있다 |
| **업스트림 모델** | 해당 인스턴스가 실제로 제공하는 모델 ID와 단가 정보 | 같은 모델이라도 공식 API와 OpenRouter에서 모델 ID·가격이 다른 점을 구분한다 |

## 3. 모델 카탈로그와 별칭(Alias) 라우팅 — 제안

- **모델·단가 등록 보조:** 프로바이더의 모델 목록 API(`/v1/models`, `/v1beta/models`)로 업스트림 모델을 일괄 불러올 수 있고, OpenRouter 공개 모델 목록에서 기본 단가와 입력 토큰 임계값별 장문 구간 단가(`min_prompt_tokens`별 구간)를 모델별 또는 일괄로 자동 채울 수 있다. 시간대별 변동 단가처럼 구간 모델로 표현할 수 없는 override는 제외한다.

클라이언트가 보내는 모델 이름과 실제 프로바이더 모델을 분리해 **가상 모델(라우팅 규칙)**로 연결한다.

### 모델 목록(`/v1/models`) 노출 범위 — 확정

- 클라이언트가 `/v1/models` 또는 `/v1beta/models`(Gemini 형식)를 호출하면 시스템 전체 모델을 노출하지 않고, 호출한 API Key 소유자의 **[정책 그룹](./policy-groups.md)에서 허용된 모델과 본인이 등록한 [BYOK](./auth-and-accounts.md) 모델만** 반환한다.

### 왜 별칭과 리다이렉트가 필요한가

- 사용자가 모델 이름을 직접 지정할 수 있는 도구(`claude --model gpt-5`, `codex -m claude-sonnet`, OpenWebUI 모델 선택창)는 라우터의 `/v1/models`가 내려주는 가상 모델 이름을 그대로 골라 호출하면 된다.
- 반면 일부 코딩 에이전트는 **내부 보조 작업(제목 요약, 빠른 검색 등)에 특정 벤더의 경량 모델 이름을 고정해서 호출**하곤 한다(예: Claude Code가 보조 작업에 `claude-*-haiku*`를 자동 호출).
- 이를 해결하기 위해 세 가지 연결 방식을 함께 제공한다.

| 방식 | 동작 예시 |
| --- | --- |
| **가상 모델 직접 호출** | `claude-sonnet` → 1순위 `Anthropic 공식 / claude-sonnet-4-5`, 실패 시 2순위 `OpenRouter` |
| **별칭·패턴 매핑** | `claude-*-haiku*` 요청이 들어오면 사내에 등록된 `gpt-5-mini` 또는 `사내 경량 vLLM`으로 자동 연결 |
| **API Key별 기본 모델 지정 (선택)** | 모델 이름을 바꿀 수 없는 클라이언트를 위해, 특정 API Key에 «기본 강제 모델»을 지정하면 그 모델로 라우팅 |

### 클라이언트 모델 수식어 접미사(`[1m]` 등) 자동 대응 — 확정

Claude Code 등 일부 클라이언트는 1M(100만) 토큰 확장 컨텍스트 모드를 호출할 때 모델 이름 뒤에 **`[1m]`** 접미사를 붙여 요청하기도 한다(예: `claude-sonnet-4-5[1m]`, `sonnet[1m]`, 또는 교차 호출 시 `gpt-5[1m]`). 업스트림 API에 `[1m]`이 붙은 문자열을 그대로 전달하면 존재하지 않는 모델 오류가 발생하므로 라우터가 다음과 같이 처리한다.

1. **명시적 별칭 우선:** 관리자가 `...[1m]` 형태의 이름 자체를 특정 가상 모델이나 별칭으로 직접 등록해 둔 경우에는 그 매핑을 최우선으로 따른다.
2. **접미사 자동 분리(`base_model` + `context_1m` 플래그):** 별도 등록이 없더라도 모델 이름 끝에 `[1m]`(대소문자 무관, `[1M]` 포함)이 붙어 있으면 라우터가 접미사를 분리해 **기본 모델 이름**으로 가상 모델과 허용 권한을 해석하고, 요청 컨텍스트에 **1M 확장 컨텍스트 요청 플래그**를 기록한다.
3. **업스트림 프로바이더별 전달 처리(제안):**
   - 모든 업스트림 요청의 `model` 필드에서는 `[1m]`을 제거한 실제 업스트림 모델 ID(예: `claude-sonnet-4-5`, `gpt-5`, `gemini-2.5-pro`)를 보낸다.
   - **Anthropic 업스트림:** 1M 컨텍스트 활성화용 베타 헤더(예: `anthropic-beta: context-1m-2025-08-07`, 관리자 웹 페이지에서 헤더 값 수정 가능)를 기존 `anthropic-beta` 헤더에 중복 없이 병합해 전달한다.
   - **비-Anthropic 교차 업스트림(OpenAI, Gemini, OpenRouter, 제3자 서버):** `[1m]`과 Anthropic 전용 베타 헤더를 제거하고 대상 모델 ID로 정상 호출한다(대상 모델의 최대 컨텍스트 한도를 초과하거나 미지원 기능 정책에 걸리는 경우 해당 가상 모델의 설정에 따라 처리).
   - **기록 및 단가 연동:** 요청 로그 메타데이터에 `[1m]` 확장 컨텍스트 사용 여부를 남기고, 장문 컨텍스트 구간별 할증 요금([사용량 제한과 화폐 단위](./usage-and-currency.md))을 정산에 반영한다.

## 4. 프로토콜 교차 변환 방식 — 제안

모든 요청을 무조건 분해·변환하면 같은 규격끼리 호출할 때도 프로바이더 고유 기능이 손실될 수 있다. 따라서 **직통 경로**와 **변환 경로**를 나눈다.

```mermaid
flowchart TD
    IN["클라이언트 요청 (OpenAI / Anthropic / Gemini / Embeddings)"] --> CHECK{"입구 규격 == 출구 어댑터 규격?"}
    CHECK -- "같음 (예: Claude Code → Anthropic, Gemini CLI → Gemini)" --> PASS["원본 직통 전달: 전용 필드 100% 보존, 스트림 사용량·기록 수집"]
    CHECK -- "다름 (예: Codex → Claude, Claude Code → GPT/Gemini)" --> CONV["공통 내부 포맷 변환: 메시지·도구 호출·SSE·임베딩 실시간 변환"]
```

### 교차 변환이 반드시 책임지는 핵심 항목

1. **시스템 지시문:** Anthropic 상단 `system` ↔ OpenAI `instructions` / `developer`·`system` ↔ Gemini `systemInstruction` 상호 변환.
2. **도구 호출과 결과(Tool Use):** 코딩 에이전트의 핵심 기능. 도구 JSON Schema 정의(Gemini `functionDeclarations` 포함), 병렬 도구 호출 ID 매핑, 도구 실행 결과 메시지를 규격에 맞게 변환.
3. **실시간 스트리밍(SSE):** OpenAI, Anthropic, Gemini 각 규격의 스트리밍 이벤트 순서에 맞춰 상태 머신으로 실시간 청크 변환.
4. **Responses API의 이전 응답 이어가기(`previous_response_id`):** Codex CLI 등이 이전 대화를 생략하고 `previous_response_id`만 보낼 때, 뒤쪽이 상태를 저장하지 않는 Anthropic·Gemini·Chat Completions 서버라도 라우터가 직전 대화 맥락을 복원해 이어서 전달.
5. **임베딩 교차 변환:** `/v1/embeddings`와 Gemini `:embedContent`(`:batchEmbedContents`) 사이의 텍스트 입력·벡터 응답·차원(`dimensions`) 옵션을 상호 변환하고 동일하게 토큰/비용 차감 및 로그 기록을 수행.
6. **보조 엔드포인트 호환:** Claude Code의 `/v1/messages/count_tokens` 및 Gemini `:countTokens` 요청도 대상 모델 기준으로 추정 토큰 수를 응답해 클라이언트 오류를 방지.

### 1:1 대응이 안 되는 기능의 처리 — 확정

- **매핑 가능한 기능은 단계별로 변환(제안):** 이미지·문서 첨부 포맷 변환, 추론 강도(`reasoning_effort` ↔ `thinking budget`) 단계 매핑. 다른 모델로 대화 도중 전환할 때 검증할 수 없는 벤더 전용 암호화 서명 블록은 안전하게 제외하거나 텍스트 맥락으로 정리.
- **대상 모델이 지원하지 않는 전용 기능(확정):** **관리자가 가상 모델마다 처리 방식을 선택**할 수 있다.
  - **기본값 — 명확한 에러 안내:** 조용히 무시해 엉뚱한 결과를 내는 대신, 클라이언트 형식에 맞는 에러로 지원되지 않는 기능임을 즉시 알린다.
  - **선택 옵션 — 미지원 항목 제외 후 호출:** 호환성을 우선해야 할 때 관리자가 해당 가상 모델에서 미지원 옵션만 제외하고 호출하도록 설정할 수 있다.

## 5. 다중 키 풀과 장애 우회(Fallback) — 제안

- **키 풀(Key Pool):** 하나의 프로바이더 인스턴스에 여러 개의 API Key를 넣어 부하를 고르게 분산하고, 응답 시작 전에 `429`(호출 한도 초과)가 오면 풀 안의 다른 키로 즉시 재시도한다.
- **프로바이더 간 Fallback:** 가상 모델에 1순위·2순위 대상을 지정해 두면, 1순위 프로바이더 장애 시 2순위 프로바이더(예: 공식 API → OpenRouter)로 자동 전환한다(스트리밍 첫 바이트가 클라이언트로 나가기 전까지만 재시도).

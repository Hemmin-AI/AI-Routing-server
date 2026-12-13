# AI-Routing-server

어떤 AI 클라이언트(Codex CLI, Claude Code, Gemini CLI, OpenWebUI 등)든 하나의 BaseURL과 각자 발급받은 라우터 API Key로 연결하고, 사용자·정책 그룹·할당량·충전 잔액·메타데이터 기록을 관리하는 **셀프호스팅 LLM 게이트웨이**입니다.

- [설계 문서 전체 보기](./docs/README.md)

## 빠른 시작 (Docker Compose)

```bash
cp .env.example .env
# .env 파일의 POSTGRES_PASSWORD와 MASTER_KEY(openssl rand -base64 32)를 설정하세요.
docker compose up -d --build
```

브라우저에서 `http://localhost:8080`에 접속해 **최초 계정을 가입하면 자동으로 최고 «관리자»**가 됩니다. 이후 프로바이더, 모델, 별칭, 정책 그룹, 화폐·시간대 등 모든 운영 설정을 관리자 웹 UI에서 바로 구성할 수 있습니다.

## 주요 구현 기능 (1단계)

- **단일 바이너리 (Go + React `//go:embed`)**: React + TypeScript + Vite + Tailwind CSS + shadcn/ui + 다국어(`i18n`, 한국어/영어) UI 내장
- **입구 4+1 규격 같은 형식 직통 패스스루 & 스트리밍(SSE) 사용량 추적**:
  - OpenAI Chat Completions (`/v1/chat/completions`), Responses (`/v1/responses`), Embeddings (`/v1/embeddings`), Models (`/v1/models`)
  - Anthropic Messages (`/v1/messages`, `/v1/messages/count_tokens`) + Claude Code `[1m]` 접미사 자동 분리 및 `anthropic-beta` 병합
  - Google Gemini Native (`/v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens`, `:embedContent`, `:batchEmbedContents`, `/v1beta/models`)
- **계정·정책 그룹·권한 분리**:
  - 최초 가입자 자동 관리자(동시성 안전 DB 트랜잭션), 이후 가입자 기본 «사용자» 그룹(초기 한도 `0`으로 채팅 제한)
  - `/v1/*`·`/v1beta/*`(API Key 전용) ↔ `/me/*`(세션+CSRF, 본인 범위 강제·IDOR 방지) ↔ `/admin/*`(세부 권한 검사 및 선택적 별도 포트 `ADMIN_LISTEN_ADDR` 분리)
- **정산 및 다국어 화폐 표시**:
  - nano-USD(`1e-9 USD`) 정밀도 원장, 그룹 기본 할당량(토큰 단순 합계 또는 `$` 비용, 일/월 기준일/가입일 기준 N일/초기화 없음, 관리자 시간대 설정) 우선 차감 후 개인 충전형 잔액 분할 차감, 고정/자동 환율 표시

## 로컬 개발 및 테스트

```bash
make build-web
make test-race
make build
```

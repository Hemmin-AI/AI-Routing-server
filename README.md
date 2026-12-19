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

## 주요 구현 기능 (1~2단계)

- **단일 바이너리 (Go + React `//go:embed`)**: React + TypeScript + Vite + Tailwind CSS + shadcn/ui + 다국어(`i18n`, 한국어/영어) UI 내장
- **입구 4+1 규격 직통 패스스루 & 실시간 교차 프로토콜 변환**:
  - OpenAI Chat Completions (`/v1/chat/completions`), Responses (`/v1/responses`), Embeddings (`/v1/embeddings`), Models (`/v1/models`)
  - Anthropic Messages (`/v1/messages`, `/v1/messages/count_tokens`) + Claude Code `[1m]` 접미사 자동 분리 및 `anthropic-beta` 병합
  - Google Gemini Native (`/v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens`, `:embedContent`, `:batchEmbedContents`, `/v1beta/models`)
  - 같은 형식은 100% 원본 직통 패스스루, 다른 형식은 공통 내부 포맷(Canonical IR)으로 실시간 스트리밍(SSE)·병렬 도구 호출·`previous_response_id` 대화 상태 복원·임베딩·토큰 추정(`/count_tokens`·`:countTokens`) 변환
  - 모델 별칭/와일드카드 패턴, API Key별 기본 강제 모델(`forced_model`), 가상 모델별 미지원 기능 정책(`error` / `strip`)
- **대화 기록 정책(①~⑥), 민감정보 마스킹 & 보관 기간 자동 만료**:
  - 시스템 기본값 + 정책 그룹별 ①~⑥ 덮어쓰기, 가입 직후 온보딩 «데이터 공유 및 대화 기록» 단일 토글
  - AES-256-GCM 암호화 본문 저장소(`BodyStore`), 실시간 업스트림 원본 유지 + 저장 본문 민감정보 마스킹(내장 프리셋 6종 + 커스텀 RE2 정규식 및 관리자 샘플 테스트)
  - 보관 기간 자동 만료 워커(비용·토큰 집계 메타데이터는 유지), 사용자 소프트 삭제 및 관리자 본문 열람 감사 로그
- **약관 및 대화 기록 고지(다국어 `i18n` 템플릿)**:
  - 초기 설치 시 기본 비활성화, 관리자 웹 페이지에서 활성화·Markdown 편집·버전 개정·문서 추가 가능
  - 대화 기록 고지 내 현재 서버 기록 정책 자동 요약 영역 표시, 약관 개정 또는 기록 정책 변경 시 웹 재동의(기존 라우터 API Key 호출은 중단 없이 유지)
  - > **법률 면책 안내:** 기본 제공되는 한국어·영어 약관 예시 템플릿은 운영 편의를 위한 참고 자료이며 **법률 자문이 아닙니다**. 각 운영자는 자기 관할 법령과 조직 정책에 맞게 반드시 검토·수정하여 사용해야 합니다.
- **계정·정책 그룹·정산 및 다국어 화폐 표시**:
  - 최초 가입자 자동 관리자(동시성 안전 DB 트랜잭션), 이후 가입자 기본 «사용자» 그룹(초기 한도 `0`으로 채팅 제한)
  - `/v1/*`·`/v1beta/*`(API Key 전용) ↔ `/me/*`(세션+CSRF, 본인 범위 강제·IDOR 방지) ↔ `/admin/*`(세부 권한 검사 및 선택적 별도 포트 `ADMIN_LISTEN_ADDR` 분리)
  - nano-USD(`1e-9 USD`) 정밀도 원장, 그룹 기본 할당량 우선 차감 후 개인 충전형 잔액 분할 차감, 고정/자동 환율 표시
- **관리자 모델 운영 도구**:
  - 프로바이더 모델 목록 자동 조회·일괄 등록, OpenRouter 단가 및 다단계 장문 컨텍스트 구간 단가 자동 채우기
  - 모델 플레이그라운드(`/playground`, `self.playground` 권한 — 기본 «사용자» 그룹 포함): 허용된 가상 모델의 실제 라우팅·폴백·교차 프로토콜 변환을 스트리밍 대화로 테스트(할당량·요청 기록은 일반 API 호출과 동일하게 적용)

## 로컬 개발 및 테스트

```bash
make build-web
make test-race
make build
```

## CI/CD

GitHub Actions 워크플로(`.github/workflows/ci-cd.yml`)가 PR 생성 및 `main` 푸시 시 다음을 자동으로 수행합니다.

- **CI**: 프론트엔드(`web`) `npm ci`·프로덕션 빌드, `go vet ./...`, 격리된 PostgreSQL 서비스 컨테이너를 사용한 전체 `go test -p 1 ./...`, 단일 바이너리 빌드 및 아티팩트 업로드
- **CD (`main` 푸시)**: CI 성공 후 Dockerfile 멀티스테이지 빌드로 컨테이너 이미지를 생성해 GHCR(`ghcr.io/<owner>/<repo>:latest`, `sha-<commit>`)에 푸시

운영 서버에서 최신 이미지를 반영하려면 `main` 머지 후 다음을 실행합니다.

```bash
docker pull ghcr.io/<owner>/<repo>:latest
# 이후 docker compose 또는 운영 환경의 이미지 태그를 갱신해 재기동
```

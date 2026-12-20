# AI-Routing-server

[English](README.md) | **한국어**

어떤 AI 클라이언트(Codex CLI, Claude Code, Gemini CLI, OpenWebUI 등)든 하나의 BaseURL과 각자 발급받은 라우터 API Key로 연결하고, 사용자·정책 그룹·할당량·충전 잔액·메타데이터 기록을 관리하는 **셀프호스팅 LLM 게이트웨이**입니다.

- [설계 문서 전체 보기](./docs/README.md)

## Railway 배포

[![Deploy on Railway](https://railway.com/button.svg)](https://railway.com/new/template?template=https%3A%2F%2Fgithub.com%2FHemmin-AI%2FAI-Routing-server&plugins=postgresql&envs=MASTER_KEY&MASTER_KEYDesc=Generate+a+32-byte+key+with+openssl+rand+-base64+32)

루트의 `Dockerfile`을 자동으로 감지해 배포하며, Railway가 주입하는 `PORT` 환경 변수에 맞춰 서버가 `:$PORT`로 수신 대기합니다(`LISTEN_ADDR`을 지정하면 그 값이 우선).

1. 위 **Deploy on Railway** 버튼을 눌러 GitHub 저장소 기반 프로젝트와 PostgreSQL 서비스를 생성합니다.
2. 앱 서비스의 **Variables**에서 다음을 설정합니다.
   - `DATABASE_URL` = `${{Postgres.DATABASE_URL}}` (PostgreSQL 서비스 이름이 다르면 해당 이름으로 참조)
   - `MASTER_KEY` = `openssl rand -base64 32`로 생성한 32바이트 base64 키(또는 64자리 hex)
   - HTTPS 도메인 운영 시 `SECURE_COOKIES=true` 권장
3. **Settings → Networking → Generate Domain**으로 공개 도메인을 생성합니다. Railway 기본 대상 포트 설정(`PORT` 사용)을 그대로 두면 되고, 헬스체크가 필요하면 경로를 `/healthz`로 지정할 수 있습니다.
4. 배포가 완료되면 공개 도메인에 접속해 최초 계정을 가입합니다. 최초 가입자는 자동으로 최고 «관리자»가 됩니다.

## 원격 설치 (GitHub Releases)

저장소를 클론하지 않고도 GitHub Release에 첨부된 사전 빌드 바이너리(linux/darwin, amd64/arm64)를 내려받아 설치할 수 있습니다. 설치 스크립트는 `checksums.txt`의 SHA-256 체크섬을 검증한 뒤 바이너리를 설치합니다.

**최신 릴리스 설치** (일반 사용자는 `~/.local/bin`, root는 `/usr/local/bin`)

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
```

**특정 버전 설치**

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --version v0.1.0
```

**설치 경로 지정**

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --dir /opt/ai-routing-server/bin
```

### systemd 서비스로 설치 (Linux, root)

PostgreSQL이 준비된 서버에서 다음처럼 실행하면 바이너리 설치와 함께 `airouter` 시스템 사용자, `/etc/ai-routing-server/ai-routing-server.env`, `/etc/systemd/system/ai-routing-server.service`, 로컬 `ai-routing-updater.service`를 생성하고 서비스를 활성화합니다. `MASTER_KEY`를 지정하지 않으면 안전한 랜덤 키를 자동 생성해 환경 파일에 기록합니다.

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh \
  | sudo env DATABASE_URL='postgres://airouter:airouter@127.0.0.1:5432/airouter?sslmode=disable' \
      LISTEN_ADDR=':8080' sh -s -- --systemd
```

- 기존 환경 파일이 있으면 보존됩니다. 덮어쓰려면 `--force`를 추가하세요.
- `ADMIN_LISTEN_ADDR`, `SECURE_COOKIES`, `SHUTDOWN_TIMEOUT` 등 추가 환경 변수는 `sudo env VAR=value ...`로 전달하거나 설치 후 `/etc/ai-routing-server/ai-routing-server.env`를 직접 편집한 뒤 `systemctl restart ai-routing-server`로 반영할 수 있습니다.
- 업데이트는 같은 설치 스크립트를 다시 실행하거나, 아래의 systemd 관리자 업데이트 기능을 사용할 수 있습니다.

### Release 배포

`.github/workflows/release.yml`은 `v*` 형식의 태그가 푸시되면 프론트엔드 빌드 → 4개 플랫폼 바이너리 빌드 → `install.sh`·아카이브·`checksums.txt` 첨부 GitHub Release 생성까지 자동으로 수행합니다.

```bash
git tag v0.1.0
git push origin v0.1.0
```

## 시스템 업데이트

- `ai-routing-server --version`과 `/api/version`에서 빌드 버전·커밋·빌드 시각을 확인할 수 있습니다. `/readyz`는 DB 연결과 최신 마이그레이션 적용 여부를 검사합니다.
- 서버는 주기적으로 GitHub 최신 Release를 확인합니다(`UPDATE_CHECK_ENABLED` 기본 `true`, `UPDATE_CHECK_INTERVAL` 기본 `24h`, `UPDATE_REPO`, 미러용 `UPDATE_API_BASE_URL`). 결과와 릴리스 변경 사항은 관리자 콘솔 **시스템 설정 → 시스템 업데이트**에 표시됩니다.
- `install.sh --systemd`로 설치한 native systemd 환경에는 root 소유의 독립 `ai-routing-updater` 서비스가 로컬 Unix 소켓으로 실행됩니다. `admin.update` 권한을 가진 관리자는 같은 화면에서 업데이트를 적용할 수 있습니다.
  - 순서: 릴리스 다운로드 → `checksums.txt` SHA-256 검증 → 서비스 중지·요청 드레인 → `pg_dump`/`pg_restore`로 PostgreSQL 백업 및 검증 → 바이너리 교체 → 서비스 시작 → `/readyz` 확인.
  - 백업·설치·기동·준비 상태 확인 중 실패하면 이전 바이너리로 자동 복구합니다. 백업 이후 발생한 과금·사용량 기록을 보호하기 위해 **데이터베이스는 자동 복원하지 않습니다**.
  - 컨테이너 배포에서는 업데이트 확인 알림만 제공됩니다. Docker·Railway 등은 새 이미지/릴리스를 재배포해 업데이트하세요.

## 백업 및 복구

백업은 `pg_dump`/`pg_restore`를 사용합니다(명령을 실행하는 호스트에 PostgreSQL 16 클라이언트 도구 필요).

```bash
# 커스텀 형식 백업 생성·검증 + .sha256 체크섬, 최근 5개 보관
DATABASE_URL='postgres://...' ai-routing-server backup --dir /var/backups/ai-routing-server --keep 5

# 복구 (먼저 서비스 중지, --confirm 필요, 체크섬 검증 후 실행)
sudo systemctl stop ai-routing-server
DATABASE_URL='postgres://...' ai-routing-server restore /var/backups/ai-routing-server/ai-routing-server_YYYYMMDDTHHMMSSZ.dump --confirm
sudo systemctl start ai-routing-server
```

복구는 `--clean --if-exists --single-transaction`으로 실행됩니다. `MASTER_KEY`와 환경 파일은 별도의 안전한 위치에 백업하세요. `MASTER_KEY`를 잃으면 암호화된 프로바이더 키, BYOK 인증 정보, 2FA 비밀키, 저장된 본문을 복호화할 수 없습니다. DB 백업과 같은 디렉터리에 평문 `MASTER_KEY`를 보관하지 마세요.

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
- **Release (`v*` 태그 푸시)**: `.github/workflows/release.yml`이 linux/darwin·amd64/arm64 바이너리 아카이브, `install.sh`, `checksums.txt`를 GitHub Release에 첨부

운영 서버에서 최신 이미지를 반영하려면 `main` 머지 후 다음을 실행합니다.

```bash
docker pull ghcr.io/<owner>/<repo>:latest
# 이후 docker compose 또는 운영 환경의 이미지 태그를 갱신해 재기동
```

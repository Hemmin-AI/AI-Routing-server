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

저장소를 클론하지 않고도 GitHub Release에 첨부된 사전 빌드 바이너리(linux/darwin, amd64/arm64)를 내려받아 설치할 수 있습니다. 설치 스크립트는 `checksums.txt`의 SHA-256 체크섬을 검증한 뒤 바이너리를 설치합니다. root Linux + systemd 환경에서는 로컬 PostgreSQL이 준비되지 않았으면 자동 설치하고 `airouter` 데이터베이스를 구성한 뒤 systemd 서비스(`ai-routing-server`, `ai-routing-updater`, 매일 백업 타이머)를 설치하고 서버를 시작합니다.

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

### 자동 systemd 설치 (Linux, root)

root Linux + systemd 환경에서 `install.sh`를 실행하면 자동으로 다음을 수행합니다.

1. PostgreSQL이 준비되지 않았으면 `apt-get`으로 로컬 PostgreSQL을 설치·기동합니다(대화형에서 거부하면 기존 `DATABASE_URL`을 입력받습니다).
2. `airouter` 역할·데이터베이스를 생성/갱신하고 무작위 `DATABASE_URL`과 `MASTER_KEY`를 `/etc/ai-routing-server/ai-routing-server.env`(권한 `0600`)에 기록합니다.
3. 터미널이 있으면 수신 포트를 묻습니다(기본 `8080`; 비대화형은 `8080` 또는 `PORT`/`LISTEN_ADDR` 사용). 이후 `airouter` 사용자, `ai-routing-server.service`, `ai-routing-updater.service`, `ai-routing-backup.timer`를 생성합니다.
4. 서비스를 시작하고 `/readyz`가 정상이 될 때까지 기다린 뒤 공개 URL을 출력합니다. 브라우저로 해당 URL에 접속해 최초 계정을 가입하면 자동으로 관리자가 됩니다.

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
# 기존 DB를 사용하는 예:
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh \
  | sudo env DATABASE_URL='postgres://airouter:pass@127.0.0.1:5432/airouter?sslmode=disable' PORT=8080 sh
# 바이너리만 설치(systemd/PostgreSQL 미구성):
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --no-systemd
```

- 기존 환경 파일이 있으면 보존됩니다. 덮어쓰려면 `--force`를 추가하세요.
- systemd 설치를 강제하려면 `--systemd`, 건너뛰려면 `--no-systemd`를 사용하세요.
- `ADMIN_LISTEN_ADDR`, `SECURE_COOKIES`, `TRUSTED_PROXY_CIDRS`, `PUBLIC_BASE_URL`, `SHUTDOWN_TIMEOUT` 등 추가 환경 변수는 `sudo env VAR=value ...`로 전달하거나 설치 후 `/etc/ai-routing-server/ai-routing-server.env`를 직접 편집한 뒤 `systemctl restart ai-routing-server`로 반영할 수 있습니다.
- 리버스 프록시 뒤에서 운영할 때는 `TRUSTED_PROXY_CIDRS`에 프록시 IP/CIDR 목록(예: `127.0.0.1/32,10.0.0.0/8`)을, `PUBLIC_BASE_URL`에 외부 공개 URL을 설정하세요. `TRUSTED_PROXY_CIDRS`가 없으면 전달된 클라이언트 IP 헤더를 무시하며 모든 프록시 클라이언트가 하나의 인증 속도 제한 버킷을 공유합니다.
- 업데이트는 같은 설치 스크립트를 다시 실행하거나, 아래의 systemd 관리자 업데이트 기능을 사용할 수 있습니다.

### Release 배포

`.github/workflows/release.yml`은 `v*` 형식의 태그가 푸시되면 프론트엔드 빌드 → 4개 플랫폼 바이너리 빌드 → `install.sh`·아카이브·`checksums.txt`·`manifest.json`(서명 활성화 시 `manifest.json.sig` 포함) 첨부 GitHub Release 생성까지 자동으로 수행합니다.

```bash
git tag v0.1.0
git push origin v0.1.0
```

릴리스 서명은 Ed25519 키를 생성해 개인키를 저장소 시크릿 `RELEASE_SIGNING_KEY`에 저장하면 활성화됩니다. 릴리스 빌드는 공개키를 바이너리에 내장하며, 이후 업데이터는 유효한 `manifest.json` 서명을 요구합니다.

```bash
openssl genpkey -algorithm ED25519 -out release-signing-key.pem
gh secret set RELEASE_SIGNING_KEY < release-signing-key.pem
# release-signing-key.pem은 안전한 오프라인 위치에 보관하고 커밋하지 마세요.
```

공개키가 내장되지 않은 경우에도 서명을 강제하려면 `UPDATE_REQUIRE_SIGNATURE=true`를 설정하고, 별도 공개키(base64 PEM)를 사용하려면 `UPDATE_SIGNING_PUBLIC_KEY`를 설정하세요. 서명 설정 이전에 빌드된 릴리스는 서명되지 않습니다.

## 시스템 업데이트

- `ai-routing-server --version`과 `/api/version`에서 빌드 버전·커밋·빌드 시각을 확인할 수 있습니다. `/readyz`는 DB 연결, 필수 마이그레이션 적용, 시스템 설정 로딩, AES-GCM 암호화 왕복 검사를 수행합니다.
- 서버는 주기적으로 GitHub Release를 확인하며 결과와 릴리스 변경 사항은 관리자 콘솔 **시스템 설정 → 시스템 업데이트**에 표시됩니다. 관리자 화면에서 자동 확인 여부, 확인 주기(1~168시간), 릴리스 채널(`stable`/`beta`)을 설정할 수 있습니다. 환경 변수 `UPDATE_CHECK_ENABLED`, `UPDATE_CHECK_INTERVAL`, `UPDATE_CHANNEL`, `UPDATE_REPO`, `UPDATE_API_BASE_URL`을 명시하면 저장된 설정보다 우선합니다.
- `install.sh --systemd`로 설치한 native systemd 환경에는 root 소유의 독립 `ai-routing-updater` 서비스(별도 `ai-routing-updater` 바이너리)가 로컬 Unix 소켓으로 실행됩니다. `admin.update` 권한을 가진 관리자는 같은 화면에서 업데이트 적용, 최근 업데이트 기록 확인, 이전 바이너리로 수동 롤백을 할 수 있습니다.
  - 순서: 릴리스 다운로드 → 서명된 `manifest.json`(릴리스에 공개키가 내장된 경우)·호환성 메타데이터·아카이브 SHA-256 검증 → 다운그레이드 차단(`UPDATE_ALLOW_DOWNGRADE=true`로만 허용) 및 `minimum_upgrade_from` 검사 → 디스크 여유 공간 확인(`UPDATE_MIN_FREE_MB`, 기본 256MB) → 서비스 중지·요청 드레인 → `pg_dump`/`pg_restore`로 PostgreSQL 백업 및 검증 → 바이너리 교체 → 서비스 시작 → `/readyz` 확인.
  - `manifest.json`에는 `channel`, `minimum_upgrade_from`, `schema_version`, `requires_migration`, `requires_restart`, `rollback_compatible`, `security_update`가 포함됩니다. 마이그레이션 파일에 `-- rollback-compatible: false`가 있으면 해당 릴리스는 자동·수동 바이너리 롤백이 비활성화됩니다.
  - 업데이트 적용·롤백(`admin.update`) 시 관리자 비밀번호를 다시 입력해야 하며 감사 로그에 기록됩니다.
  - 드레인 중에는 `/readyz`가 `draining`을 반환하고, 신규 `/v1/*`·`/v1beta/*`·`/me/playground/chat` 요청은 `Retry-After`와 함께 `503`을 받으며, 이미 접수된 요청은 `SHUTDOWN_TIMEOUT`까지 완료됩니다. 기동 시 예약 복구는 15분보다 오래된 예약만 해제해 중첩 인스턴스에 영향을 주지 않습니다.
  - 백업·설치·기동·준비 상태 확인 중 실패하면 이전 바이너리로 자동 복구합니다. 백업 이후 발생한 과금·사용량 기록을 보호하기 위해 **데이터베이스는 자동 복원하지 않으며**, 수동 롤백도 바이너리만 복원합니다.
  - 업데이트 전 백업 보관 개수(1~50), 웹훅·이메일 알림, 예약 자동 적용(UTC `HH:MM`, 하루 최대 1회, 기본 비활성, systemd 설치 전용)을 관리자 업데이트 설정에서 변경할 수 있습니다. 웹훅은 JSON POST를 보내므로 외부 CI/CD나 플랫폼 배포 훅을 트리거할 수 있습니다.
  - 컨테이너 배포에서는 업데이트 확인 알림만 제공됩니다. 이미지 기반 Docker Compose 배포는 `docker-compose.ghcr.yml`을 병합한 뒤 Docker 호스트에서 `COMPOSE_FILE=docker-compose.yml:docker-compose.ghcr.yml scripts/docker-update.sh`를 실행하고(Docker 소켓을 앱 컨테이너에 마운트하지 마세요), Railway는 배포 훅 또는 수동 재배포, Kubernetes는 GitOps/CD 컨트롤러로 Deployment 이미지를 갱신하세요.

### 업데이트 리허설

운영 호스트에 적용하기 전에 실제 서명된 릴리스 자산으로 비루트 샌드박스 리허설을 수행할 수 있습니다(가짜 systemctl/pg_dump shim 사용, 호스트 서비스·DB 미변경):

```bash
TARGET_VERSION=v0.5.0 OLD_VERSION=v0.4.0 sh scripts/rehearsal-updater.sh
```

실제 `ai-routing-server`·`ai-routing-updater` 바이너리를 내려받아 서명 manifest를 검증하고 업데이트를 수행한 뒤, 준비 상태 실패를 강제로 주입해 자동 롤백까지 검증합니다. staging systemd 호스트에서는 추가로 `systemctl status ai-routing-server ai-routing-updater`, `journalctl -u ai-routing-updater`, 백업 파일, 관리자 업데이트·롤백, DB 복사본 대상 `restore-drill`을 확인한 뒤 운영에 적용하세요.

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

복구는 `--clean --if-exists --single-transaction`으로 실행됩니다. `install.sh --systemd`는 매일 03:00(시스템 시간)에 백업하는 `ai-routing-backup.timer`도 활성화합니다(최근 7개 보관, `/var/lib/ai-routing-server/backups`).

```bash
# 복구 리허설: 같은 서버의 임시 DB에 복원 후 schema_migrations 확인 뒤 임시 DB 삭제
DATABASE_URL='postgres://...' ai-routing-server restore-drill /var/backups/ai-routing-server/ai-routing-server_YYYYMMDDTHHMMSSZ.dump
```

환경 파일과 `MASTER_KEY`는 패스프레이즈로 암호화된 별도 파일(AES-256-GCM + Argon2id)로 백업하세요. 패스프레이즈는 서버·백업 디렉터리 밖에 보관해야 합니다.

```bash
BACKUP_PASSPHRASE='a-long-passphrase' ai-routing-server backup-secrets \
  --env-file /etc/ai-routing-server/ai-routing-server.env \
  --out /secure/ai-routing-server-secrets.enc

# 복구 (먼저 서비스 중지, --confirm 시 환경 파일 덮어쓰기)
sudo systemctl stop ai-routing-server
BACKUP_PASSPHRASE='a-long-passphrase' ai-routing-server restore-secrets \
  --in /secure/ai-routing-server-secrets.enc --out /etc/ai-routing-server/ai-routing-server.env --confirm
sudo systemctl start ai-routing-server
```

`MASTER_KEY`를 잃으면 암호화된 프로바이더 키, BYOK 인증 정보, 2FA 비밀키, 저장된 본문을 복호화할 수 없습니다. DB 백업과 같은 디렉터리에 평문 `MASTER_KEY`를 보관하지 마세요.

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

- **CI**: 마이그레이션 가드레일(`scripts/check-migrations.sh`가 배포된 마이그레이션 수정 및 검토되지 않은 파괴적 SQL 차단), 프론트엔드(`web`) `npm ci`·프로덕션 빌드, `go vet ./...`, 격리된 PostgreSQL 서비스 컨테이너를 사용한 전체 `go test -p 1 ./...`, 단일 바이너리 빌드 및 아티팩트 업로드
- **CD (`main` 푸시)**: CI 성공 후 Dockerfile 멀티스테이지 빌드로 컨테이너 이미지를 생성해 GHCR(`ghcr.io/<owner>/<repo>:latest`, `sha-<commit>`)에 푸시
- **Release (`v*` 태그 푸시)**: `.github/workflows/release.yml`이 linux/darwin·amd64/arm64 바이너리 아카이브, `install.sh`, `checksums.txt`를 GitHub Release에 첨부

운영 서버에서 최신 이미지를 반영하려면 `main` 머지 후 다음을 실행합니다.

```bash
docker pull ghcr.io/<owner>/<repo>:latest
# 이후 docker compose 또는 운영 환경의 이미지 태그를 갱신해 재기동
```

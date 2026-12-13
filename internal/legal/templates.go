package legal

import (
	"context"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

// TemplateRepo is the minimal interface needed to seed default legal documents.
type TemplateRepo interface {
	SeedIfMissing(ctx context.Context, docs []domain.LegalDocument) error
}

// DefaultLegalTemplates returns the built-in i18n (Korean & English) starter templates.
// Operators can customize them freely in the Admin Web UI.
func DefaultLegalTemplates() []domain.LegalDocument {
	return []domain.LegalDocument{
		{
			ID:           uuid.MustParse("00000000-0000-0000-0000-000000000101"),
			Slug:         "terms-of-service",
			DocType:      "terms",
			Version:      1,
			IsRequired:   true,
			Enabled:      true,
			DisplayOrder: 10,
			Translations: map[string]domain.LegalTranslation{
				"ko": {
					Title: "서비스 이용약관",
					ContentMD: `# 서비스 이용약관

> **안내:** 이 문서는 운영 편의를 위한 기본 예시 템플릿이며 **법률 자문이 아닙니다**. 운영자는 관할 법령과 조직 정책에 맞게 내용을 검토·수정하여 사용해야 합니다.

## 1. 목적 및 운영 주체
본 약관은 **[운영 주체/조직명]**(이하 "운영자")이 셀프호스팅으로 제공하는 AI-Routing-server LLM 게이트웨이 서비스의 이용 조건과 책임 사항을 규정합니다.

## 2. 계정 및 라우터 API Key 관리
- 사용자는 본인 계정과 발급받은 라우터 API Key를 안전하게 관리해야 하며 제3자와 공유할 수 없습니다.
- 키 유출이 의심되는 경우 즉시 웹 화면에서 해당 키를 폐기하고 재발급해야 합니다.
- 사용량 할당량 및 충전 잔액은 관리자가 지정한 정책 그룹 기준에 따라 적용됩니다.

## 3. 금지 행위
- 시스템 보안 우회, 타인의 계정·키·기록에 대한 무단 접근 시도
- 조직 보안 정책이나 관련 법령에 위반되는 불법·유해 콘텐츠 생성 또는 민감 정보 무단 유출

## 4. 문의처
운영 관련 문의: **[관리자 이메일 또는 연락처]**`,
				},
				"en": {
					Title: "Terms of Service",
					ContentMD: `# Terms of Service

> **Notice:** This document is a starter template provided for convenience and **does not constitute legal advice**. Operators must review and adapt it to their applicable laws and organizational policies.

## 1. Scope & Operator
These terms govern use of this self-hosted AI-Routing-server LLM gateway operated by **[Organization / Operator Name]**.

## 2. Account & Router API Key Responsibilities
- You are responsible for safeguarding your account credentials and issued Router API Keys. Do not share keys with unauthorized parties.
- Revoke any suspected compromised key immediately via the user web portal.
- Model access, rate limits, and token/USD quotas are governed by your assigned Policy Group.

## 3. Prohibited Conduct
- Attempting to bypass access controls, quota accounting, or access another user's keys or records.
- Violating applicable laws, upstream model provider terms, or internal organizational security policies.

## 4. Contact
Operator contact: **[Admin Email or Contact Info]**`,
				},
			},
		},
		{
			ID:           uuid.MustParse("00000000-0000-0000-0000-000000000102"),
			Slug:         "privacy-policy",
			DocType:      "privacy",
			Version:      1,
			IsRequired:   true,
			Enabled:      true,
			DisplayOrder: 20,
			Translations: map[string]domain.LegalTranslation{
				"ko": {
					Title: "개인정보 처리방침",
					ContentMD: `# 개인정보 처리방침

> **안내:** 이 문서는 기본 예시 템플릿이며 **법률 자문이 아닙니다**. 운영자는 관할 법령에 맞게 반드시 검토·수정해야 합니다.

## 1. 수집하는 항목
- **계정 정보:** 이메일 주소, 표시 이름, 비밀번호 해시(Argon2id), 소속 정책 그룹
- **사용량 메타데이터:** 요청 시각, 요청 모델, 토큰 수, 발생 비용(USD 기준), 응답 상태 및 지연 시간
- **대화 본문(기록 활성 시):** 프롬프트, 시스템 지시문, 도구 호출·결과, 첨부 파일 및 모델 응답

## 2. 제3자(외부 모델 프로바이더) 전송
모델 호출을 수행하기 위해 요청 내용은 관리자가 연결한 외부 또는 사내 LLM 프로바이더(예: OpenAI, Anthropic, Google, OpenRouter 등)로 전송됩니다.

## 3. 보관 기간 및 보호 조치
- 저장되는 대화 본문과 자격 증명은 암호화(AES-256-GCM)하여 보관합니다.
- 대화 본문은 관리자가 설정한 보관 기간에 따라 자동 만료·파기되며, 비용·사용량 정산 메타데이터는 통계 및 예산 관리 목적으로 유지됩니다.

## 4. 개인정보 보호 문의
담당자: **[개인정보 보호 담당자 / 연락처]**`,
				},
				"en": {
					Title: "Privacy Policy",
					ContentMD: `# Privacy Policy

> **Notice:** This document is a starter template and **does not constitute legal advice**. Operators must review and adapt it to their jurisdiction.

## 1. Data Collected
- **Account Data:** Email address, display name, password hash (Argon2id), and assigned policy group.
- **Usage Metadata:** Request timestamps, requested model, token counts, USD-based cost, HTTP status, and latency.
- **Conversation Bodies (when enabled):** Prompts, system instructions, tool calls/results, attachments, and model responses.

## 2. Upstream Model Providers
To fulfill model invocations, requests are transmitted to the configured upstream LLM providers (e.g., OpenAI, Anthropic, Google, OpenRouter, or self-hosted endpoints).

## 3. Retention & Security
- Stored conversation bodies and provider credentials are encrypted at rest (AES-256-GCM).
- Conversation bodies expire automatically according to the administrator-configured retention period, while non-body billing metadata is retained for quota and accounting integrity.

## 4. Privacy Contact
Contact: **[Privacy Officer / Email]**`,
				},
			},
		},
		{
			ID:           uuid.MustParse("00000000-0000-0000-0000-000000000103"),
			Slug:         "conversation-logging-notice",
			DocType:      "logging_notice",
			Version:      1,
			IsRequired:   true,
			Enabled:      true,
			DisplayOrder: 30,
			Translations: map[string]domain.LegalTranslation{
				"ko": {
					Title: "대화 기록 및 데이터 처리 고지",
					ContentMD: `# 대화 기록 및 데이터 처리 고지

> **안내:** 이 문서는 기본 예시 템플릿이며 **법률 자문이 아닙니다**. 위 자동 요약 영역에 표시되는 현재 서버 설정과 함께 확인해 주세요.

## 1. 기록 범위 및 목적
대화 본문 기록이 활성화된 경우(관리자 강제 기록 또는 사용자 선택 기록 동의 시) 요청 프롬프트, 시스템 지시문, 도구 호출·결과, 첨부 내용 및 모델 응답 전체가 저장될 수 있습니다.

## 2. 관리자 열람 및 감사
- 기록 열람 권한을 보유한 관리자는 보안 감독, 품질 점검 또는 내부 에이전트·모델 개선 목적 범위 내에서 저장된 대화 본문을 열람할 수 있습니다.
- 관리자의 본문 열람 행위는 시스템 감사 로그에 기록됩니다.

## 3. 사용자 삭제(소프트 삭제) 안내
- 사용자가 본인 화면에서 대화 기록을 삭제하는 경우 **사용자 화면에서만 숨김 처리(소프트 삭제)** 되며, 데이터베이스 및 암호화 저장소에는 보관 기간 만료 또는 관리자의 영구 삭제 전까지 남아 있을 수 있습니다.
- 법적 파기 요청이나 영구 삭제가 필요한 경우 시스템 관리자에게 요청해 주세요.`,
				},
				"en": {
					Title: "Conversation Logging & Data Notice",
					ContentMD: `# Conversation Logging & Data Notice

> **Notice:** This document is a starter template and **does not constitute legal advice**. Please review it together with the live server policy summary shown above.

## 1. Scope of Recording
When conversation body logging is active (either by administrator forced policy or your account opt-in), full prompts, system instructions, tool calls/results, attachments, and model responses may be stored.

## 2. Administrator Access & Auditing
- Authorized administrators may inspect stored conversation bodies for security oversight, troubleshooting, or internal agent/model improvement.
- Administrator body views are recorded in the system audit log.

## 3. User Deletion Semantics (Soft Delete)
- Deleting a conversation log from your user portal performs a **soft delete (hiding it from your view only)**. The underlying record remains accessible to authorized administrators until the retention period expires or an administrator performs a hard delete.
- Contact your system administrator to request permanent deletion.`,
				},
			},
		},
	}
}

// EnsureDefaultLegalDocuments seeds the 3 standard documents if they do not exist yet.
func EnsureDefaultLegalDocuments(ctx context.Context, repo TemplateRepo) error {
	if repo == nil {
		return nil
	}
	return repo.SeedIfMissing(ctx, DefaultLegalTemplates())
}

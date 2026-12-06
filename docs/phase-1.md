# Phase 1 구현 범위와 인수 기준

**상태: 제안.** 제품 범위와 로드맵의 기준은 [서비스 개요](./overview.md)다. 아래의 단계 구분과 합격 기준은 제안이다. 용어는 [용어집](./GLOSSARY.md)을 따른다.

## 첫 릴리스에서 할 수 있어야 하는 일

운영자는 동일 규격의 Provider Instance를 여러 개 등록하고, 각각의 모델·인증 정보·단가를 관리할 수 있다. 클라이언트는 하나의 베이스 URL과 Virtual Key로 허용된 Virtual Model을 호출한다. Virtual Key는 `Authorization: Bearer`와 `x-api-key` 어느 쪽으로 보내도 된다. 같은 규격으로 연결할 때는 제공자 기능을 가능한 한 보존하고, 다른 규격으로 연결할 때는 지원하기로 한 동작을 변환한다. 호출 비용은 사용량과 연결되며, 여러 요청이 동시에 들어와도 같은 예산을 중복해서 쓸 수 없어야 한다.

## 구현 순서

| 단계 | 산출물 | 완료 기준 |
| --- | --- | --- |
| 0. 설정 수단 | 부트스트랩 파일, [관리 API](./admin-api.md), 로컬 업스트림 스텁 | 빈 데이터베이스로 기동하면 부트스트랩이 Workspace와 Admin Key를 만든다. Admin Key 없이 기동하면 실패한다. 관리 API로 Provider Instance와 단가를 등록한 뒤 조회로 확인한다. 대시보드는 이 API를 그대로 호출하는 화면만 두고 별도 로직을 두지 않는다. |
| 1. 같은 규격으로 호출 | Workspace, Virtual Key, Provider Instance, Credential Pool, Virtual Model 및 Model Alias | 같은 규격·같은 모델 ID를 가진 두 Provider Instance를 독립적으로 설정한다. 별칭으로 호출하면 등록된 대상으로 연결되고, 권한이 없으면 업스트림 요청이 발생하지 않는다. OpenRouter형 모델 ID와 인스턴스 헤더를 보존한다. |
| 2. 다른 규격으로 호출 | `/v1/chat/completions`, `/v1/responses`, `/v1/messages`의 [프로토콜 변환](./protocol-contract.md) | 지원하는 텍스트·도구 호출·SSE 및 `previous_response_id` 시나리오가 통과한다. 이미지 입력은 교차 규격에서 변환되고, [추론 요청은 교차 규격에서 호출 전에 거부](./protocol-contract.md#vision과-reasoning)된다. 변환할 수 없는 기능은 성공처럼 응답하지 않는다. |
| 3. 키 풀과 장애 경계 | Sticky, Round-Robin, Weighted / Least-Used, Smart Hybrid | 고정 세션에서 같은 자격 증명이 선택되고, Round-Robin은 가용 자격 증명을 순환한다. 응답 헤더 전송 전에 업스트림이 429를 반환하면 Smart Hybrid가 같은 인스턴스의 가용 자격 증명으로 전환한다. 전환 대상이 [오류 분류](./protocol-contract.md#오류-분류)에 포함되고 요청당 최대 Attempt를 넘지 않을 때만 전환한다. |
| 4. 비용과 감사 | [예약 금액 계산](./data-and-security.md#예약-금액-계산), Pricing Version, Budget Hold, Settlement, Credit Ledger, 비동기 Request Log, [요청 ID 조회](#요청-추적-인수-기준) | [데이터·정산·보안 설계](./data-and-security.md)의 동시성·중복 처리·장애 복구·격리 기준을 만족한다. 요청 ID 조회가 아래 네 시나리오를 통과한다. |

**경계 제안:** Phase 1의 자동 전환은 같은 Provider Instance 안으로 제한한다. Phase 2·3의 범위는 [서비스 개요의 로드맵](./overview.md#로드맵)을 따른다. Phase 3 PII 가드레일이 아직 없다는 것은 Phase 1에서 인증 정보나 대화 본문을 제한 없이 보관해도 된다는 뜻이 아니다.

관리 화면은 0단계에 최소 범위로 포함한다. 설정 리소스를 조회·생성·수정하는 화면을 React로 만들고 `//go:embed`로 바이너리에 넣되, 로그인과 권한 관리는 Phase 2의 대시보드 범위로 남긴다. 대시보드를 위해 관리 API를 따로 만들지 않고 같은 API를 호출한다.

## 요청 추적 인수 기준

[요청 ID로 라우팅 결과 확인](./data-and-security.md#요청-id로-라우팅-결과-확인)을 다음 시나리오로 검증한다.

- 별칭 요청의 응답 헤더에서 받은 ID로 실제 모델과 Provider Instance를 확인할 수 있다. 이후 라우팅 설정을 변경해도 당시 결정이 그대로 조회된다.
- 헤더 전 업스트림 429로 자격 증명을 전환한 경우에는 두 시도와 전환 사유가 보인다. 헤더 전송 후 응답이 끊긴 경우에는 커밋 이후라 재시도하지 않았다는 사유가 보인다.
- 사용량이 누락되면 비용은 0원이 아닌 `unresolved`로 표시된다. 재확인 기간이 끝나면 예약액이 잠정 확정되고, 조회는 그 사실과 사유를 보여 준다. 감사 큐를 지연시켜도 조회는 기록 지연과 정산 상태를 구분한다.
- 다른 Workspace 운영자는 같은 ID로 조회할 수 없다. 본문 보관을 끈 상태에서도 진단이 가능하고, 조회 결과에는 본문·자격 증명 원문이 없다.

## 호환성 검증 매트릭스

| 클라이언트 규격 | 업스트림 규격 | 반드시 검증할 동작 |
| --- | --- | --- |
| Claude Code / Messages | Messages | 같은 규격에서 전용 블록과 스트림 이벤트 보존, Virtual Key 미전달 |
| Claude Code / Messages | Chat Completions | 시스템 지시문, 도구 호출과 결과의 연결, 정상·오류 스트림 종료 |
| Codex CLI / Responses | Responses | 동일 규격의 스트리밍 응답과 이전 응답 참조 |
| Codex CLI / Responses | Messages | 두 번째 턴의 `previous_response_id` 복원, 도구 결과 후속 전달 |
| OpenWebUI / Chat Completions | Chat Completions 및 Messages | 비스트리밍·스트리밍 텍스트를 모두 검증하고, 사용량 누락을 0으로 처리하지 않음 |
| Chat Completions 호환 클라이언트 | OpenRouter형 연결 | 벤더 접두사가 붙은 모델 ID와 운영자가 설정한 전용 헤더 보존 |
| Vision 지원 클라이언트 | 다른 규격의 Vision 모델 | 이미지 입력이 대상 형식으로 변환되고, 받지 못하는 형식은 호출 전에 오류 |
| 추론 요청 클라이언트 | 다른 규격의 모델 | 교차 규격 추론 요청이 조용히 꺼지지 않고 호출 전에 거부됨 |

먼저 로컬 업스트림 스텁으로 정상 응답, 잘린 스트림, 클라이언트 취소, 429, 사용량 누락을 재현한다. 그 뒤 실제 클라이언트로 확인하고 클라이언트 버전, 제공자 및 모델, 테스트한 기능을 기록한다. 위 표는 출시 전 목표이며, 현재 호환성이 검증됐다는 뜻이 아니다. 출시 전 같은 규격과 교차 규격의 첫 토큰 지연 및 최대 동시 스트림 수를 측정해 목표값을 확정한다. 그때까지의 임시 합격선은 같은 규격 스트림의 첫 토큰이 2초 이내인 것이다.

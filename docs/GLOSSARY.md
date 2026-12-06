# AI-Routing-server 용어집

클라이언트가 호출할 수 있는 모델 이름, 실제 연결 대상, 사용 비용을 부담하는 주체를 구분한다. 운영 문서와 코드에서 아래 영문 이름을 같은 의미로 사용한다.

## 인증과 정책

**Workspace**: 멤버십, 호출 정책, 사용 이력의 기본 격리 단위. 개인 설치에서는 하나의 **Workspace**로도 운영할 수 있다.

**User**: 관리 기능에 접근하거나 **Workspace**의 멤버로 정책을 부여받는 사람의 신원.

**Membership**: 특정 **Workspace**에서 **User**가 갖는 역할과 소속 관계.

**Virtual Key**: 클라이언트가 라우터를 호출할 때 사용하는 **Workspace** 범위의 자격 증명. 업스트림 제공자에게 전달되는 **Provider Credential**과 다르다.
_Avoid_: 구분 없이 쓰는 «API Key»

**Account Policy**: **Membership**에 적용되는 모델 허용 범위, 사용량 제한, 과금 규칙의 집합. 로그인 신원 자체를 뜻하지 않는다.

## 모델과 연결

**Protocol Adapter**: 특정 API 규격으로 요청과 응답을 읽고 쓰는 변환기. 연결 주소나 인증 주체를 뜻하지 않는다.

**Provider Instance**: **Protocol Adapter**를 통해 요청을 보낼 수 있는 구체적인 업스트림 연결 대상. 같은 제공자의 연결도 운영 환경이나 설정이 다르면 별개의 인스턴스다.

**Provider Credential**: 라우터가 **Provider Instance**에 인증하는 데 사용하는 자격 증명.
_Avoid_: 구분 없이 쓰는 «API Key»

**Credential Pool**: 하나의 **Provider Instance**에 연결된 교체 가능한 **Provider Credential**의 집합.

**Upstream Model**: 특정 **Provider Instance**가 모델 ID로 식별하는 실제 모델.

**Virtual Model**: **Workspace**에서 클라이언트 호출 대상으로 공개하는 모델. 하나 이상의 **Upstream Model**을 라우팅 대상으로 삼을 수 있다.

**Model Alias**: 동일한 **Virtual Model**을 가리키는 다른 호출 이름.

**Route Target**: **Virtual Model**이 호출 시 선택할 수 있는 **Upstream Model**과 그 우선순위.

**Credential 선택 방식**: 한 **Credential Pool** 안에서 이번 호출에 쓸 **Provider Credential**을 고르는 규칙. 고정 세션은 **Sticky**, 순환은 **Round-Robin**, 가중치나 현재 사용량에 따라 고르는 방식은 **Weighted / Least-Used**, 기본 고정을 유지하다 한도나 동시성에 닿으면 다른 자격 증명으로 우회하는 방식은 **Smart Hybrid**라고 부른다. **Smart Hybrid**가 기본값이다.

## 요청 처리

**Request**: 하나의 클라이언트 호출에 대응하는 처리 단위. 하나 이상의 **Attempt**를 가질 수 있고, 최종 **Settlement**는 최대 하나다.

**Attempt**: 특정 **Provider Instance**와 **Provider Credential**로 보내는 한 번의 업스트림 시도. 재시도는 **Request**를 되돌리지 않고 **Attempt**를 추가한다.

**Response State**: `previous_response_id`로 다음 호출을 이어갈 때 쓰는 저장 데이터. **Request Log**와 목적이 다르다.

**Unresolved**: 사용량을 확인하지 못해 복구 대상으로 남은 **Request**의 상태. 0원 정산과 구별한다.

**Unknown**: 기록이 없어 값을 모르는 조회 필드. **Unresolved** 상태와 달리 필드 단위의 표시다.

## 사용량과 정산

**Budget Bucket**: **Membership**의 과금 범위와 기간을 나눈 예산 단위. 하나 이상의 **Budget Hold**를 가진다.

**Pricing Version**: 특정 **Upstream Model**에 적용되는 시점별 단가 스냅샷.

**Budget Hold**: 진행 중인 요청의 예상 비용을 위해 가용 예산에서 임시로 확보한 금액.

**Settlement**: 요청의 귀속 비용을 확정하고 관련 **Budget Hold**를 종료하는 처리.

**Credit Ledger**: 확정된 금액의 이동을 추적하는 불변 원장.

**Request Log**: 단일 **Request**의 처리 결과와 호출 메타데이터를 담는 감사 기록. 비용의 확정 근거인 **Credit Ledger**와 목적이 다르다.

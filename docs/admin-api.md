# 관리 API와 기본값

**상태: 제안.** 운영자가 라우터를 설정하는 최소 계약이다. 대시보드는 이 API의 클라이언트이며 별도 구현을 두지 않는다.

## 부트스트랩

최초 실행에는 설정할 대상이 없으므로 관리 API로 아무것도 만들 수 없다. 그래서 시작 시 한 번만 읽는 부트스트랩 파일로 첫 Workspace와 Admin Key를 만든다.

```yaml
# config/bootstrap.yaml — 최초 기동 시 1회만 적용
workspace:
  name: personal
admin_key:
  from_env: ROUTER_ADMIN_KEY   # 파일에 원문을 쓰지 않는다
```

- 부트스트랩은 이미 Workspace가 있으면 아무것도 하지 않는다. 재적용으로 키를 재발급하지 않는다.
- `ROUTER_ADMIN_KEY`가 없으면 서버는 기동을 거부한다. 값을 빈 문자열로 대체하지 않는다.
- 이후 모든 설정은 관리 API로 한다. 부트스트랩 파일은 Workspace와 Admin Key 외의 값을 받지 않는다.

## 인증

- 관리 API는 `Authorization: Bearer <Admin Key>`만 받는다. Virtual Key로는 호출할 수 없고, Admin Key로는 `/v1/*`를 호출할 수 없다.
- Admin Key도 Virtual Key와 같은 방식으로 해시만 저장하고 발급 시 한 번만 원문을 보여 준다. 폐기는 즉시 적용한다.
- Phase 2 대시보드는 같은 Admin Key를 브라우저에 두지 않고, 로그인 후 발급하는 세션 쿠키로 이 API를 호출한다. API 표면은 그대로 둔다.

## 리소스

모든 경로는 `/admin/v1` 아래에 있고, 목록 조회·단건 조회·생성·수정·비활성화를 제공한다. 비활성화는 삭제 대신 상태를 바꾸며, 과거 Request가 참조하는 행을 지우지 않는다.

| 리소스 | 경로 | 핵심 필드 |
| --- | --- | --- |
| Provider Instance | `/providers` | 이름, 어댑터 종류, 베이스 URL, 허용 헤더, 기능 프로필 |
| Provider Credential | `/providers/{id}/credentials` | 자격 증명 원문(쓰기 전용), 상태. 조회 응답에는 식별자만 나온다 |
| Upstream Model | `/providers/{id}/models` | 실제 모델 ID, 최대 출력 토큰 기본값, 기능 |
| Pricing Version | `/models/{id}/pricing` | 입력·출력·캐시·추론 단가, 통화, `effective_from` |
| Virtual Model | `/virtual-models` | 공개 이름, Route Target과 우선순위 |
| Model Alias | `/virtual-models/{id}/aliases` | 별칭 이름 |
| Virtual Key | `/virtual-keys` | 허용 모델, IP 제한, 만료일. 원문은 생성 응답에서만 보인다 |
| Budget Bucket | `/budgets` | 과금 범위, 기간, 한도 |
| 요청 조회 | `/requests/{request_id}` | [조회 결과의 계약](./data-and-security.md#조회-결과의-계약) |

공통 규칙은 세 가지다. 변경은 다음 요청부터 적용하고 진행 중인 요청의 설정을 바꾸지 않는다. 수정 요청은 읽은 시점의 버전을 함께 보내 충돌을 감지한다. 모든 변경은 누가·언제·무엇을 바꿨는지 감사 기록에 남기고, 자격 증명 원문은 기록하지 않는다.

조회도 같은 원칙을 따른다. 관리 API로 요청·감사 데이터를 조회하면 접근 기록을 남기며, 삭제는 [감사 데이터 접근](./data-and-security.md#감사-데이터-접근)의 절차를 따른다.

## 설정 기본값

아래 값이 초기값이며 모두 관리 API로 바꿀 수 있다. 다른 문서는 값을 다시 적지 않고 [이 표](#설정-기본값)를 링크한다.

| 설정 | 기본값 | 비고 |
| --- | --- | --- |
| 업스트림 전체 타임아웃 | 600초 | 스트림을 포함한 한 Attempt의 상한 |
| 첫 토큰 타임아웃 | 60초 | 넘으면 오류 분류의 전환 대상 |
| 요청당 최대 Attempt | 2회 | 최초 시도 1회 + 전환 1회 |
| Response State TTL | 24시간 | `previous_response_id` 복원 가능 기간 |
| Response State 크기 상한 | 1 MiB | 커밋 전에 판단하며, 넘으면 [이어가기를 거부한다](./protocol-contract.md#저장-한도와-실패-처리) |
| 미확인 비용 재확인 기간 | 24시간 | 끝나면 예약액을 잠정 확정한다 |
| 감사 메타데이터 보관 | 90일 | Request Log 기준 |
| 대화 본문 보관 | 꺼짐 | Workspace가 켜면 30일이 기본 |
| 모델별 최대 출력 토큰 | 필수 입력 | 없으면 하드 한도 요청을 거부한다 |

모델별 최대 출력 토큰을 기본값으로 채우지 않는 이유는, 예약 상한을 임의로 정하면 예산 초과를 막을 수 없기 때문이다. 값이 없는 모델은 비용 상한을 계산할 수 없으므로 [예약](./data-and-security.md#예약-금액-계산)에서 거부한다.
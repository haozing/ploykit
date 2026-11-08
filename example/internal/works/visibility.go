package works

import "errors"

// visibility 状态机（docs/12 §5.2：private↔in_review→public|rejected|removed；
// public→private 随时）。取值常量与迁移表集中在本文件——域内所有可见性读写
// 只经这两个纯函数，不散落字符串比较。
const (
	VisibilityPrivate  = "private"
	VisibilityInReview = "in_review"
	VisibilityPublic   = "public"
	VisibilityRejected = "rejected"
	VisibilityRemoved  = "removed"
)

// visibilityValues 是合法取值全集（入参枚举校验用）。
var visibilityValues = map[string]bool{
	VisibilityPrivate: true, VisibilityInReview: true, VisibilityPublic: true,
	VisibilityRejected: true, VisibilityRemoved: true,
}

// ErrInvalidTransition 是状态机拒绝迁移时的统一错误（handler 映射 400）。
var ErrInvalidTransition = errors.New("visibility transition not allowed")

// canTransition 报告 from→to 是否为合法迁移。
//
//	 private    → in_review    作者提交审核（创建时请求 public 也落这里——强制先审后发）
//	 in_review  → private      作者撤回
//	 in_review  → public       审核通过【仅审核角色：审核端点本期不做（V2），届时
//	                           由审核专用端点走本函数，作者侧无通路】
//	 in_review  → rejected     审核驳回【仅审核角色，同上】
//	 in_review  → removed      审核下架【仅审核角色，同上】
//	 public     → private      作者随时取消公开（docs/12 §5.2「public→private 随时」）
//	 public     → removed      运营下架【仅审核角色，同上】
//	 rejected   → private      作者知悉驳回（可改后重新提交）
//	 rejected   → in_review    作者重新提交
//
// 反向一律非法：private→public 直接跳过审核被状态机拒绝（服务端强制先审后发，
// docs/12 §5.5）；removed 是运营终态（作者侧不可见，读取路径一律 404 同口径）。
func canTransition(from, to string) bool {
	if from == to {
		return true // 同态 no-op（PUT 语义：重复提交不报错）
	}
	switch from {
	case VisibilityPrivate:
		return to == VisibilityInReview
	case VisibilityInReview:
		return to == VisibilityPrivate || to == VisibilityPublic ||
			to == VisibilityRejected || to == VisibilityRemoved
	case VisibilityPublic:
		return to == VisibilityPrivate || to == VisibilityRemoved
	case VisibilityRejected:
		return to == VisibilityPrivate || to == VisibilityInReview
	case VisibilityRemoved:
		return false // 终态
	}
	return false
}

// resolveVisibility 把「作者请求的目标可见性」解析为落库值。
// 服务端强制先审后发（docs/12 §5.5）：请求 public 时 private/rejected 一律落
// in_review（HTTP 层的 202 语义由 handler 给出），不存在作者侧直通 public 的
// 通路；in_review→public 仅审核角色（审核端点本期不做）。requested 为空串 =
// 不改可见性。非法请求返回 ErrInvalidTransition。
func resolveVisibility(current, requested string) (string, error) {
	if requested == "" || requested == current {
		return current, nil
	}
	if !visibilityValues[requested] || !visibilityValues[current] {
		return "", ErrInvalidTransition
	}
	target := requested
	// 强制送审：作者请求 public → 经 in_review（in_review 重复请求 = 已在审，
	// 落回 in_review 而非直通 public——作者侧永不存在绕审通路，docs/12 §5.5）。
	if target == VisibilityPublic && current != VisibilityPublic {
		target = VisibilityInReview
	}
	if !canTransition(current, target) {
		return "", ErrInvalidTransition
	}
	return target, nil
}

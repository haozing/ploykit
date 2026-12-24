package legal

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The legal_* settings key group (LC-1, audit L5): legal identity values the
// framework registers on the settings store so products never copy KeySpecs
// by hand — every key lands on the generic admin settings card with env
// fallback for free. All six are deliberately NON-sensitive and PUBLIC (they
// feed the public /config legal block); none may ever seal or mask.

const (
	KeyEntityName    = "legal_entity_name"
	KeyEntityAddress = "legal_entity_address"
	KeyJurisdiction  = "legal_jurisdiction"
	KeyContactEmail  = "legal_contact_email"
	KeyBillingModel  = "legal_billing_model"
	KeyMinAge        = "legal_min_age"
)

// knownPlaceholders is the closed set a Doc.Placeholders entry may name:
// the six legal_* settings keys plus the two live-value placeholders the
// Wire callbacks resolve (payment_processor_name via Config.ProcessorName,
// site_url via Config.SiteURL). RegisterDocs rejects names outside this set;
// it cannot inspect product copy, so actual template substitution remains the
// product's responsibility (Module.Placeholders resolves every value here).
var knownPlaceholders = map[string]bool{
	KeyEntityName:            true,
	KeyEntityAddress:         true,
	KeyJurisdiction:          true,
	KeyContactEmail:          true,
	KeyBillingModel:          true,
	KeyMinAge:                true,
	"payment_processor_name": true,
	"site_url":               true,
}

var legalEmailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// KeySpec describes one legal_* settings key for registration on the
// settings store. It mirrors the framework settings.KeySpec field set so the
// composition layer (app) adapts it without the legal package importing the
// settings domain (A3).
type KeySpec struct {
	Key         string
	Description string
	Sensitive   bool
	// Public marks the key as publishable in the public /config payload.
	Public    bool
	Env       string
	Default   string
	Validate  func(value string) error
	Normalize func(value string) string
}

// KeySpecs returns the whole legal_* key group in display order. Wire
// registers them; the descriptions double as the admin card's field help.
// Empty values are valid for most of the group: an unfilled legal key is a
// first-class state the compliance card red-lights, not a validation error.
// The billing model is the exception: once docs are registered, an empty or
// mismatched value would fail the next boot, so Validate rejects it up front.
func KeySpecs() []KeySpec {
	return []KeySpec{
		{
			Key:         KeyEntityName,
			Env:         "LEGAL_ENTITY_NAME",
			Public:      true,
			Description: "法定名称：个人经营者填个人法定姓名（如 Zhang San），公司填注册全称（如 Acme Pte. Ltd.）——用于条款/隐私政策的主体占位符；缺值时合规对账卡亮红灯",
			Validate: func(v string) error {
				return cappedLen(v, 200, KeyEntityName)
			},
		},
		{
			Key:         KeyEntityAddress,
			Env:         "LEGAL_ENTITY_ADDRESS",
			Public:      true,
			Description: "注册地址：公司填注册办公地址（如 1 Example Street, Singapore 089xxx）；个人经营者可留空（对账卡提示但不阻断）",
			Validate: func(v string) error {
				return cappedLen(v, 500, KeyEntityAddress)
			},
		},
		{
			Key:         KeyJurisdiction,
			Env:         "LEGAL_JURISDICTION",
			Public:      true,
			Description: "管辖法表述，写入条款 governing law 条款（如 the laws of Singapore / 中华人民共和国法律）",
			Validate: func(v string) error {
				return cappedLen(v, 200, KeyJurisdiction)
			},
		},
		{
			Key:         KeyContactEmail,
			Env:         "LEGAL_CONTACT_EMAIL",
			Public:      true,
			Description: "法务/隐私统一联系邮箱（如 legal@example.com）：隐私政策与 DSAR（数据主体请求）的联系入口；空 = 未配置（对账卡红灯）",
			Validate:    validateContactEmail,
		},
		{
			Key:         KeyBillingModel,
			Env:         "LEGAL_BILLING_MODEL",
			Public:      true,
			Description: "计费模式三选一：v1_subscription（订阅）/ v2_credits（积分）/ v3_hybrid（混合）——必须与 RegisterDocs 里 Doc.BillingModel 的声明一致，不一致时启动直接失败（模板三选一对账自动化）；未填时默认 v1_subscription（开箱最常见模式），声明 v2/v3 的站点经 settings/env 覆盖",
			Default:     BillingV1Subscription,
			Validate:    validateBillingModel,
		},
		{
			Key:         KeyMinAge,
			Env:         "LEGAL_MIN_AGE",
			Public:      true,
			Description: "最低年龄声明（COPPA/GDPR 文案提醒用）：13 或 16 等整数，写入注册年龄门槛文案；空 = 文案不声明",
			Validate:    validateMinAge,
		},
	}
}

func validateContactEmail(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil // unfilled is a state, surfaced by the compliance card
	}
	if len(v) > 254 || !legalEmailRe.MatchString(v) {
		return fmt.Errorf("%s 必须是合法邮箱地址（如 legal@example.com）或空", KeyContactEmail)
	}
	return nil
}

// validateBillingModel rejects values that would make the NEXT boot fail:
// once docs are registered, Wire requires the setting to be non-empty and to
// match every doc's declared BillingModel. The old validator only checked the
// enum and let "" through, so an admin PUT could store an empty row (which
// overrides the spec Default) or a conflicting enum value and turn the next
// restart into a crash loop. Online validation must enforce the same
// invariant the boot-time reconciliation enforces.
func validateBillingModel(v string) error {
	v = strings.TrimSpace(v)
	docs := RegisteredDocs()
	if v == "" {
		if len(docs) == 0 {
			return nil // no docs registered: nothing to reconcile yet
		}
		return fmt.Errorf("%s 不能为空：已注册 %d 份法务文档，该键必须为 %s / %s / %s 之一（留空会在下次启动时失败）",
			KeyBillingModel, len(docs), BillingV1Subscription, BillingV2Credits, BillingV3Hybrid)
	}
	if !billingModels[v] {
		return fmt.Errorf("%s 必须是 %s / %s / %s 三者之一",
			KeyBillingModel, BillingV1Subscription, BillingV2Credits, BillingV3Hybrid)
	}
	for _, d := range docs {
		if d.BillingModel != v {
			return fmt.Errorf("%s=%q 与已注册文档 %q (版本 %s) 声明的 %q 不一致——修改该键会与文档计费章节冲突，并在下次启动时失败",
				KeyBillingModel, v, d.Key, d.Version, d.BillingModel)
		}
	}
	return nil
}

func validateMinAge(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 99 {
		return fmt.Errorf("%s 必须是 1..99 的整数（如 13 或 16）或空", KeyMinAge)
	}
	return nil
}

// cappedLen is the shared "free text under a length cap" validator (runes,
// not bytes: these are human-typed names and addresses).
func cappedLen(v string, maxLen int, key string) error {
	if r := len([]rune(v)); r > maxLen {
		return fmt.Errorf("%s 最多 %d 字符（当前 %d）", key, maxLen, r)
	}
	return nil
}

package main

import (
	"errors"
	"net/mail"
	"regexp"
	"strings"

	"github.com/haozing/ploykit/settings"
)

// ga4IDRe pins the GA4 Measurement ID shape (G- followed by 4..32
// alphanumeric chars; real IDs are ~10). Validation only — the value is a
// public identifier that ships in every page's HTML, not a credential.
var ga4IDRe = regexp.MustCompile(`^G-[A-Za-z0-9]{4,32}$`)

// ga4KeySpec is the product-registered settings key behind the admin GA4
// field (docs/visitor-analytics.md Route 1 wired in example): the Measurement
// ID is a public identifier — it ships in every page's HTML once configured —
// so the key is NOT Sensitive (no sealing, rides the public /config for the
// frontend GA4Boot). Env fallback follows the "never seeded" generation: the
// env value stays live on every boot until an admin saves a DB row.
func ga4KeySpec() settings.KeySpec {
	return settings.KeySpec{
		Key:         "ga4_measurement_id",
		Env:         "GA4_MEASUREMENT_ID",
		Public:      true,
		Description: "Google Analytics 4 Measurement ID（G- 开头，GA4 管理后台 → 数据流 → 网页流详情）：配置后全站页面注入 gtag.js 统计；清空 = 停用。注意 EEA 访客需自担同意横幅合规",
		Validate: func(v string) error {
			if v == "" {
				return nil // 空 = 未配置
			}
			// 管理台 PUT 是 Validate(原始值) 在前、Normalize 在后
			// （settings/adapters/http/http.go），所以剪空白必须发生在
			// 校验内部——否则粘贴带尾随空格的 ID 会得到格式错误而非静默剪裁。
			if !ga4IDRe.MatchString(strings.TrimSpace(v)) {
				return errors.New("ga4_measurement_id 必须形如 G-XXXXXXXXXX（GA4 管理后台 → 数据流获取；空 = 停用统计）")
			}
			return nil
		},
	}
}

// exampleSettingsKeys are the product-registered settings keys: the Resend
// email channel keys and the GA4 measurement ID. Registered through app.Full
// (settings.RegisterKeys seam) so they ride the generic admin settings API
// with validation/sealing/masking and zero product-owned endpoints.
func exampleSettingsKeys() []settings.KeySpec {
	return []settings.KeySpec{
		{
			Key:         "resend_api_key",
			Description: "Resend API key（re_ 开头，控制台 API Keys 页获取）：启用 Resend 邮件通道；保存后仅以掩码回显，落库前经 PLOYKIT_SEAL_KEY 加密",
			Sensitive:   true,
			Env:         "RESEND_API_KEY",
			Validate: func(v string) error {
				if v != "" && !strings.HasPrefix(v, "re_") {
					return errors.New("resend_api_key 必须以 re_ 开头（Resend 控制台 → API Keys）")
				}
				return nil
			},
		},
		{
			Key:         "resend_from",
			Description: "Resend 发件人地址（需先在 Resend 控制台完成域名验证），如 no-reply@example.com；与 resend_api_key 同时配置后启用 Resend 通道",
			Env:         "RESEND_FROM",
			Validate: func(v string) error {
				if v == "" {
					return nil // 空 = 未配置
				}
				if _, err := mail.ParseAddress(v); err != nil {
					return errors.New("resend_from 必须是合法邮箱地址")
				}
				return nil
			},
		},
		// GA4 统计（docs/visitor-analytics.md Route 1 的 example 接线）：
		// spec 见 ga4KeySpec——抽出函数供 ga4_settings_test 共用同一份定义。
		ga4KeySpec(),
	}
}

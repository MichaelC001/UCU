package control

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Labels of buttons and menu items whose effect is hard to undo: deleting, sending,
// buying, paying. English words match whole words; Chinese matches anywhere.
var (
	risks = []struct {
		kind string
		word *regexp.Regexp
		han  []string
	}{
		{"delete", regexp.MustCompile(`(?i)\b(delete|remove|erase|discard|trash|uninstall|wipe|destroy)\b`), []string{"删除", "移除", "抹掉", "清除", "丢弃", "废纸篓", "卸载", "清空"}},
		{"send", regexp.MustCompile(`(?i)\bsend\b`), []string{"发送"}},
		{"pay", regexp.MustCompile(`(?i)\b(buy|purchase|pay|place order|transfer)\b`), []string{"购买", "支付", "付款", "下单", "提交订单", "转账"}},
	}
	// Pages where any click or typing may spend money.
	paymentURL = regexp.MustCompile(`(?i)(checkout|payment|/pay\b|/pay/|billing|cashier|收银|支付|结算)`)
)

// Risky reports whether a control's label names a hard-to-undo action.
func Risky(label string) bool { return RiskyBeyond("", label) }

// RiskyBeyond reports whether text names a hard-to-undo action of another kind than agreed
// does: who agreed to delete is not asked whether to delete, but whether to pay.
func RiskyBeyond(agreed, text string) bool {
	for _, r := range risks {
		names := func(s string) bool {
			return r.word.MatchString(s) || slices.ContainsFunc(r.han, func(w string) bool { return strings.Contains(s, w) })
		}
		if names(text) && !names(agreed) {
			return true
		}
	}
	return false
}

// PaymentPage reports whether a page address looks like a checkout or payment step,
// decoding percent-encoded paths, queries and fragments so non-ASCII terms match.
func PaymentPage(raw string) bool {
	if raw == "" {
		return false
	}
	if paymentURL.MatchString(raw) {
		return true
	}
	if u, err := url.Parse(raw); err == nil {
		if paymentURL.MatchString(u.Host+u.Path) || paymentURL.MatchString(u.Fragment) {
			return true
		}
		if q, err := url.QueryUnescape(u.RawQuery); err == nil && paymentURL.MatchString(q) {
			return true
		}
	}
	if decoded, err := url.PathUnescape(raw); err == nil && paymentURL.MatchString(decoded) {
		return true
	}
	return false
}

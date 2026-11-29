package control

import (
	"regexp"
	"strings"
)

// Labels of buttons and menu items whose effect is hard to undo: deleting, sending,
// buying, paying. English words match whole words; Chinese matches anywhere.
var (
	riskyWords = regexp.MustCompile(`(?i)\b(delete|remove|erase|discard|trash|send|buy|purchase|pay|place order|transfer|uninstall|wipe|destroy)\b`)
	riskyHan   = []string{"删除", "移除", "抹掉", "清除", "丢弃", "废纸篓", "发送", "购买", "支付", "付款", "下单", "提交订单", "转账", "卸载", "清空"}
	// Pages where any click or typing may spend money.
	paymentURL = regexp.MustCompile(`(?i)(checkout|payment|/pay\b|/pay/|billing|cashier|收银|支付|结算)`)
)

// Risky reports whether a control's label names a hard-to-undo action.
func Risky(label string) bool {
	label = strings.TrimSpace(label)
	if label == "" {
		return false
	}
	if riskyWords.MatchString(label) {
		return true
	}
	for _, w := range riskyHan {
		if strings.Contains(label, w) {
			return true
		}
	}
	return false
}

// PaymentPage reports whether a page address looks like a checkout or payment step.
func PaymentPage(url string) bool { return url != "" && paymentURL.MatchString(url) }

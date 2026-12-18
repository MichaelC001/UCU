package control

import "testing"

func TestRisky(t *testing.T) {
	for label, want := range map[string]bool{
		"Delete": true, "Move to Trash": true, "Send": true, "Buy Now": true, "Pay": true, "Place Order": true,
		"删除": true, "发送消息": true, "立即购买": true, "确认付款": true,
		"Add": false, "Sender": false, "Display": false, "Payment method": false, "Cancel": false, "取消": false, "": false,
	} {
		if got := Risky(label); got != want {
			t.Errorf("Risky(%q) = %v, want %v", label, got, want)
		}
	}
	for url, want := range map[string]bool{
		"https://shop.example.com/checkout/step2": true, "https://pay.example.com/pay/confirm": true,
		"https://example.com/billing": true, "https://example.com/payday-news": false, "https://example.com/": false,
		"https://shop.example.com/%E6%94%B6%E9%93%B6%E5%8F%B0": true,
		"https://shop.example.com/order?step=%E6%94%AF%E4%BB%98": true,
		"https://shop.example.com/#/%E7%BB%93%E7%AE%97": true,
	} {
		if got := PaymentPage(url); got != want {
			t.Errorf("PaymentPage(%q) = %v, want %v", url, got, want)
		}
	}
}

// Who agreed to one thing that is hard to undo has not agreed to another.
func TestRiskyBeyond(t *testing.T) {
	for _, c := range []struct {
		agreed, text string
		want         bool
	}{
		{"Delete", "Are you sure you want to remove this?", false},
		{"发送", "是否同时删除原文件？", true},
		{"Send", "Send this and pay now?", true},
		{"", "Delete it?", true},
		{"", "Leave the page?", false},
	} {
		if got := RiskyBeyond(c.agreed, c.text); got != c.want {
			t.Errorf("%q, then %q: %v", c.agreed, c.text, got)
		}
	}
}

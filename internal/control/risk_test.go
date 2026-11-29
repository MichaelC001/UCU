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
	} {
		if got := PaymentPage(url); got != want {
			t.Errorf("PaymentPage(%q) = %v, want %v", url, got, want)
		}
	}
}

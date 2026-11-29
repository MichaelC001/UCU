package engine

import "testing"

// A click in a tab is confirmed like one in an app when the element's name says it is
// hard to undo; a click or typing is when the page's address looks like checkout or
// payment, which is then named by host and path.
func TestWebRisk(t *testing.T) {
	for _, c := range []struct {
		name, address string
		label, page   string
	}{
		{"Place order", "https://shop.example/cart", "Place order", ""},
		{"提交订单", "https://shop.example/cart", "提交订单", ""},
		{"Delete repository", "https://github.com/me/repo/settings", "Delete repository", ""},
		{"Next", "https://example.com/docs", "", ""},
		{"", "https://shop.example/cart", "", ""}, // typing: no element name
		{"Continue", "https://shop.example/checkout/review?step=2", "", "shop.example/checkout/review"},
		{"", "https://pay.example.com/pay/123", "", "pay.example.com/pay/123"},
		{"Buy now", "https://shop.example/checkout", "Buy now", "shop.example/checkout"},
	} {
		label, page := webRisk(c.name, c.address)
		if label != c.label || page != c.page {
			t.Errorf("webRisk(%q, %q) = %q, %q; want %q, %q", c.name, c.address, label, page, c.label, c.page)
		}
	}
}

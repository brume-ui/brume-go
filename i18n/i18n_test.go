package i18n

import "testing"

func TestI18nPlaceholders(t *testing.T) {
	if got := T("zh_TW", "auth.throttle", map[string]string{"seconds": "42"}); got != "嘗試次數過多，請在 42 秒後再試。" {
		t.Errorf("zh_TW: %q", got)
	}
	if got := T("en", "auth.throttle", map[string]string{"seconds": "7"}); got != "Too many attempts. Try again in 7 seconds." {
		t.Errorf("en: %q", got)
	}
	// Longer placeholder names are replaced first, so :count is not eaten by :c.
	if got := replace("a :count b :c", map[string]string{"c": "X", "count": "3"}); got != "a 3 b X" {
		t.Errorf("replace: %q", got)
	}
}

func TestMissingKeyReturnsKey(t *testing.T) {
	if got := T("en", "nope.nothing", nil); got != "nope.nothing" {
		t.Errorf("got %q", got)
	}
	if got := T("fr", "menu.dashboard", nil); got != "儀表板" {
		t.Errorf("unknown locale should use zh_TW: %q", got)
	}
}

func TestCatalogsHaveTheSameKeys(t *testing.T) {
	for loc, cat := range catalogs {
		for k := range catalogs["zh_TW"] {
			if _, ok := cat[k]; !ok {
				t.Errorf("%s lacks %s", loc, k)
			}
		}
		if len(cat) != len(catalogs["zh_TW"]) {
			t.Errorf("%s has %d keys, zh_TW %d", loc, len(cat), len(catalogs["zh_TW"]))
		}
	}
	for _, k := range []string{"auth.failed", "auth.unauthenticated", "dashboard.welcome_title", "error.not_found.title", "error.forbidden.action", "error.server_error.title", "error.expired", "menu.dashboard", "menu.home"} {
		if _, ok := catalogs["en"][k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	if got := T("zh_CN", "error.expired", nil); got != "页面已过期，请刷新后再试一次。" {
		t.Errorf("expired zh_CN %q", got)
	}
}

func TestChoicePlural(t *testing.T) {
	cases := []struct {
		locale string
		count  int
		want   string
	}{
		{"en", 1, "Deleted 1 row"},
		{"en", 3, "Deleted 3 rows"},
		{"en", 0, "Deleted 0 rows"},
		{"zh_TW", 3, "已刪除 3 筆"},
		{"zh_TW", 1, "已刪除 1 筆"},
		{"zh_CN", 2, "已删除 2 条"},
	}
	for _, c := range cases {
		if got := Choice(c.locale, "grid.delete.done", c.count, nil); got != c.want {
			t.Errorf("%s %d: %q, want %q", c.locale, c.count, got, c.want)
		}
	}
	if got := Choice("en", "grid.delete.partial", 2, map[string]string{"total": "5"}); got != "Deleted 2 of 5 rows; the others were kept." {
		t.Errorf("partial: %q", got)
	}
	if got := Choice("en", "nope.nothing", 2, nil); got != "nope.nothing" {
		t.Errorf("missing key: %q", got)
	}
}

func TestList(t *testing.T) {
	if got := List("en", []string{"Paid", "Shipped"}); got != "Paid, Shipped" {
		t.Errorf("en: %q", got)
	}
	if got := List("zh_TW", []string{"已付款", "已出貨", "已取消"}); got != "已付款、已出貨、已取消" {
		t.Errorf("zh_TW: %q", got)
	}
	if got := List("zh_CN", nil); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestGridTexts(t *testing.T) {
	cases := []struct{ locale, key, want string }{
		{"zh_TW", "grid.search", "搜尋"},
		{"en", "grid.search", "Search"},
		{"zh_CN", "grid.search", "搜索"},
		{"en", "grid.action.done", "Done: “:label”"},
		{"zh_TW", "grid.operators.ngt", "≤"},
		{"en", "grid.operators.startWith", "starts with"},
		{"zh_CN", "grid.cell.not_text", ":attribute 必须是文本。"},
		{"zh_TW", "grid.delete.confirm_batch", "刪除所選的 {count} 筆資料？"},
		{"en", "grid.export.interrupted_generic", "Export interrupted: the file has only the rows before the error. Export again, or contact an administrator."},
		{"zh_TW", "grid.switch.off", "關閉"},
	}
	for _, c := range cases {
		if got := T(c.locale, c.key, nil); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.locale, c.key, got, c.want)
		}
	}
}

// G5c's reorder and tree texts, verbatim from brume-laravel's lang/*/grid.php.
func TestReorderTexts(t *testing.T) {
	cases := []struct{ locale, key, want string }{
		{"en", "grid.reorder.conflict", "The items have changed. Reload the page and reorder again."},
		{"zh_TW", "grid.reorder.max_depth", "最多只能有 :max 層。"},
		{"zh_CN", "grid.reorder.ids", "ids 必须是这个列表的数据编号列表。"},
		{"zh_TW", "grid.reorder.tree_parent", "樹狀列表移動時必須指定 parent（移到最上層時為 null）。"},
		{"en", "grid.tree.add_child", "Add child"},
		{"zh_TW", "grid.tree.add_child", "新增子項"},
		{"zh_CN", "grid.tree.add_child", "新增子项"},
	}
	for _, c := range cases {
		if got := T(c.locale, c.key, nil); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.locale, c.key, got, c.want)
		}
	}
	if got := T("en", "grid.reorder.max_depth", map[string]string{"max": "2"}); got != "The tree can have at most 2 levels." {
		t.Errorf("max_depth: %q", got)
	}
	for _, k := range []string{"too_many", "conflict", "both_anchors", "parent", "self", "ids", "tree_parent", "descendant", "max_depth", "tree_list"} {
		for _, loc := range []string{"en", "zh_TW", "zh_CN"} {
			if _, ok := catalogs[loc]["grid.reorder."+k]; !ok {
				t.Errorf("%s: grid.reorder.%s missing", loc, k)
			}
		}
	}
}

// Every text G3's forms, validation and uploads read is in all three catalogs.
func TestG3KeysAllLocales(t *testing.T) {
	keys := []string{
		"validation.email", "validation.url", "validation.array", "validation.string",
		"validation.after_or_equal", "validation.unique", "validation.min.string",
		"validation.min.array", "validation.max.array", "validation.list", "validation.distinct",
		"form.create_title", "form.edit_title", "form.created", "form.updated", "form.save",
		"form.password_keep", "form.foreign_upload", "form.upload_failed",
		"form.upload_too_large", "form.upload_type", "form.upload_max",
		"grid.quick_create", "error.not_found.message",
	}
	for loc, cat := range catalogs {
		for _, k := range keys {
			if v, ok := cat[k]; !ok || v == "" {
				t.Errorf("%s lacks %s", loc, k)
			}
		}
	}
	for _, c := range []struct{ locale, key, want string }{
		{"zh_CN", "validation.min.string", ":attribute 至少 :min 個字元。"},
		{"zh_TW", "form.create_title", "新增:name"},
		{"zh_CN", "form.edit_title", "编辑:name"},
		{"en", "form.created", ":name created"},
		{"zh_CN", "form.updated", "已保存更改"},
		{"zh_TW", "grid.quick_create", "快速新增"},
	} {
		if got := T(c.locale, c.key, nil); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.locale, c.key, got, c.want)
		}
	}
}

// G4a's IP lines, verbatim from brume-laravel lang/*/validation.php (en: Laravel's stock lines).
func TestG4IPKeys(t *testing.T) {
	for _, c := range []struct{ locale, key, want string }{
		{"zh_TW", "validation.ip", ":attribute 必須是有效的 IP 位址。"},
		{"zh_TW", "validation.ipv4", ":attribute 必須是有效的 IPv4 位址。"},
		{"zh_TW", "validation.ipv6", ":attribute 必須是有效的 IPv6 位址。"},
		{"zh_CN", "validation.ip", ":attribute 必须是有效的 IP 地址。"},
		{"zh_CN", "validation.ipv4", ":attribute 必须是有效的 IPv4 地址。"},
		{"zh_CN", "validation.ipv6", ":attribute 必须是有效的 IPv6 地址。"},
		{"en", "validation.ip", "The :attribute field must be a valid IP address."},
		{"en", "validation.ipv4", "The :attribute field must be a valid IPv4 address."},
		{"en", "validation.ipv6", "The :attribute field must be a valid IPv6 address."},
	} {
		if got := catalogs[c.locale][c.key]; got != c.want {
			t.Errorf("%s %s = %q, want %q", c.locale, c.key, got, c.want)
		}
	}
}

// G4a's time-zone, slider and month lines, verbatim from brume-laravel lang/*/{validation,form}.php
// (en timezone: Laravel's stock line).
func TestG4NumericKeys(t *testing.T) {
	for _, c := range []struct{ locale, key, want string }{
		{"zh_TW", "validation.timezone", ":attribute 必須是有效的時區。"},
		{"zh_CN", "validation.timezone", ":attribute 必须是有效的时区。"},
		{"en", "validation.timezone", "The :attribute field must be a valid timezone."},
		{"zh_TW", "form.slider_step", ":attribute 必須是 :step 的倍數（自 :min 起算）。"},
		{"zh_CN", "form.slider_step", ":attribute 必须是 :step 的倍数（自 :min 起算）。"},
		{"en", "form.slider_step", ":attribute must be a multiple of :step from :min."},
		{"zh_TW", "form.months.1", "一月"},
		{"zh_CN", "form.months.12", "十二月"},
		{"en", "form.months.5", "May"},
		{"en", "form.months.12", "December"},
	} {
		if got := catalogs[c.locale][c.key]; got != c.want {
			t.Errorf("%s %s = %q, want %q", c.locale, c.key, got, c.want)
		}
	}
}

// G4a's range order line, verbatim from brume-laravel lang/*/form.php.
func TestG4RangeKeys(t *testing.T) {
	for _, c := range []struct{ locale, key, want string }{
		{"zh_TW", "form.range_order", "結束值不可小於起始值。"},
		{"zh_CN", "form.range_order", "结束值不可小于起始值。"},
		{"en", "form.range_order", "The end must not be before the start."},
	} {
		if got := catalogs[c.locale][c.key]; got != c.want {
			t.Errorf("%s %s = %q, want %q", c.locale, c.key, got, c.want)
		}
	}
}

func TestG4bMapKeys(t *testing.T) {
	want := map[string][]string{
		"zh_TW": {":attribute 的格式不正確。", "請輸入緯度", "請輸入經度", "請輸入小數最多 7 位的數字，例如 25.0339", "緯度須介於 -90 到 90 之間", "經度須介於 -180 到 180 之間"},
		"zh_CN": {":attribute 的格式不正确。", "请输入纬度", "请输入经度", "请输入小数最多 7 位的数字，例如 25.0339", "纬度须介于 -90 到 90 之间", "经度须介于 -180 到 180 之间"},
		"en": {":attribute is invalid.", "Enter the latitude", "Enter the longitude", "Enter a decimal number with at most 7 decimal places, such as 25.0339",
			"Latitude must be between -90 and 90", "Longitude must be between -180 and 180"},
	}
	keys := []string{"form.map_invalid", "form.map_lat_required", "form.map_lng_required", "form.map_syntax", "form.map_lat_range", "form.map_lng_range"}
	for locale, texts := range want {
		for i, key := range keys {
			if got := catalogs[locale][key]; got != texts[i] {
				t.Errorf("%s %s = %q, want %q", locale, key, got, texts[i])
			}
		}
	}
}

func TestG4bGeocodeKeys(t *testing.T) {
	want := map[string][]string{
		"zh_TW": {"請輸入 2 到 200 個字元再搜尋。", "搜尋太頻繁，請稍後再試。", "目前無法搜尋地址，請直接輸入座標。"},
		"zh_CN": {"请输入 2 到 200 个字符再搜索。", "搜索太频繁，请稍后再试。", "目前无法搜索地址，请直接输入坐标。"},
		"en":    {"Enter 2 to 200 characters to search.", "Too many searches. Try again in a moment.", "The address search is unavailable. Enter the coordinates instead."},
	}
	keys := []string{"form.geocode_query", "form.geocode_throttled", "form.geocode_failed"}
	for locale, texts := range want {
		for i, key := range keys {
			if got := catalogs[locale][key]; got != texts[i] {
				t.Errorf("%s %s = %q, want %q", locale, key, got, texts[i])
			}
		}
	}
}

func TestG4bCaptchaKeys(t *testing.T) {
	want := map[string][]string{
		"zh_TW": {"驗證碼", ":attribute 不正確。"},
		"zh_CN": {"验证码", ":attribute 不正确。"},
		"en":    {"Captcha", "The :attribute is incorrect."},
	}
	keys := []string{"form.captcha", "validation.captcha"}
	for locale, texts := range want {
		for i, key := range keys {
			if got := catalogs[locale][key]; got != texts[i] {
				t.Errorf("%s %s = %q, want %q", locale, key, got, texts[i])
			}
		}
	}
}

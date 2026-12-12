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

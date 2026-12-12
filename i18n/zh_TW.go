package i18n

// Copied from brume-laravel lang/zh_TW/{auth,dashboard,error,menu}.php.
// error.server_error.* and error.expired* are Go additions (brume-laravel has none).
var zhTW = map[string]string{
	"auth.failed":            "帳號或密碼不正確，請再試一次。",
	"auth.throttle":          "嘗試次數過多，請在 :seconds 秒後再試。",
	"auth.username_required": "請輸入帳號。",
	"auth.email_label":       "Email",
	"auth.email_required":    "請輸入 Email。",
	"auth.email_invalid":     "請輸入有效的 Email。",
	"auth.password_required": "請輸入密碼。",
	"auth.unauthenticated":   "登入已逾時，請重新登入。",

	"dashboard.welcome_title": "歡迎使用 Brume",
	"dashboard.welcome_body":  "從左側選單開始管理你的資料。",

	"error.not_found.title":      "找不到這個頁面",
	"error.not_found.message":    "網址可能打錯了，或這個頁面已經移除。",
	"error.not_found.action":     "回到首頁",
	"error.forbidden.title":      "你沒有權限使用這個功能",
	"error.forbidden.message":    "如果需要使用，請聯絡管理員開通權限。",
	"error.forbidden.action":     "回到首頁",
	"error.server_error.title":   "系統發生錯誤",
	"error.server_error.message": "請稍後再試一次；如果問題持續，請聯絡管理員。",
	"error.server_error.action":  "回到首頁",
	"error.expired":              "頁面已過期，請重新整理後再試一次。",
	"error.expired.title":        "頁面已過期",
	"error.expired.message":      "請重新整理後再試一次。",
	"error.expired.action":       "回到首頁",

	"menu.home":      "首頁",
	"menu.dashboard": "儀表板",
}

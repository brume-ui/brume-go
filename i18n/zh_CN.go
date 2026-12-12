package i18n

// Copied from brume-laravel lang/zh_CN/{auth,dashboard,error,menu}.php.
// error.server_error.* and error.expired* are Go additions (brume-laravel has none).
var zhCN = map[string]string{
	"auth.failed":            "账号或密码不正确，请再试一次。",
	"auth.throttle":          "尝试次数过多，请在 :seconds 秒后再试。",
	"auth.username_required": "请输入账号。",
	"auth.email_label":       "Email",
	"auth.email_required":    "请输入 Email。",
	"auth.email_invalid":     "请输入有效的 Email。",
	"auth.password_required": "请输入密码。",
	"auth.unauthenticated":   "登录已超时，请重新登录。",

	"dashboard.welcome_title": "欢迎使用 Brume",
	"dashboard.welcome_body":  "从左侧菜单开始管理你的数据。",

	"error.not_found.title":      "找不到这个页面",
	"error.not_found.message":    "网址可能输错了，或这个页面已经移除。",
	"error.not_found.action":     "回到首页",
	"error.forbidden.title":      "你没有权限使用这个功能",
	"error.forbidden.message":    "如果需要使用，请联系管理员开通权限。",
	"error.forbidden.action":     "回到首页",
	"error.server_error.title":   "系统发生错误",
	"error.server_error.message": "请稍后再试一次；如果问题持续，请联系管理员。",
	"error.server_error.action":  "回到首页",
	"error.expired":              "页面已过期，请刷新后再试一次。",
	"error.expired.title":        "页面已过期",
	"error.expired.message":      "请刷新后再试一次。",
	"error.expired.action":       "回到首页",

	"menu.home":      "首页",
	"menu.dashboard": "仪表板",
}

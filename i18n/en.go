package i18n

// Copied from brume-laravel lang/en/{auth,dashboard,error,menu}.php.
// error.server_error.* and error.expired* are Go additions (brume-laravel has none).
var en = map[string]string{
	"auth.failed":            "The username or password is incorrect. Check them and try again.",
	"auth.throttle":          "Too many attempts. Try again in :seconds seconds.",
	"auth.username_required": "Enter your username.",
	"auth.email_label":       "Email",
	"auth.email_required":    "Enter your email.",
	"auth.email_invalid":     "Enter a valid email address.",
	"auth.password_required": "Enter your password.",
	"auth.unauthenticated":   "Your session has expired. Please sign in again.",

	"dashboard.welcome_title": "Welcome to Brume",
	"dashboard.welcome_body":  "Pick an item from the menu to start managing your data.",

	"error.not_found.title":      "Page not found",
	"error.not_found.message":    "The address may be mistyped, or this page has been removed.",
	"error.not_found.action":     "Back to home",
	"error.forbidden.title":      "You don't have permission to use this",
	"error.forbidden.message":    "Ask an administrator to grant you access if you need it.",
	"error.forbidden.action":     "Back to home",
	"error.server_error.title":   "Something went wrong",
	"error.server_error.message": "Try again later. If the problem continues, contact an administrator.",
	"error.server_error.action":  "Back to home",
	"error.expired":              "This page has expired. Refresh and try again.",
	"error.expired.title":        "This page has expired",
	"error.expired.message":      "Refresh and try again.",
	"error.expired.action":       "Back to home",

	"menu.home":      "Home",
	"menu.dashboard": "Dashboard",
}

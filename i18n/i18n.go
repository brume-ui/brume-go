// Package i18n holds Brume's server-side texts, copied from brume-laravel's
// lang files, keyed "<file>.<key>" (e.g. "error.not_found.title").
package i18n

import (
	"sort"
	"strconv"
	"strings"
)

// Default is the locale used for an unknown locale.
const Default = "zh_TW"

var catalogs = map[string]map[string]string{
	"zh_TW": zhTW,
	"en":    en,
	"zh_CN": zhCN,
}

// Supported reports whether locale (Laravel form, e.g. "zh_TW") has a catalog.
func Supported(locale string) bool {
	_, ok := catalogs[locale]
	return ok
}

// T returns the text for key in locale with each :name placeholder replaced
// by args[name]. An unknown locale reads the zh_TW catalog; a missing key
// returns the key itself.
func T(locale, key string, args map[string]string) string {
	cat, ok := catalogs[locale]
	if !ok {
		cat = catalogs[Default]
	}
	s, ok := cat[key]
	if !ok {
		return key
	}
	return replace(s, args)
}

// replace substitutes :name placeholders, longest names first (as Laravel
// does) so that :count is not consumed by :c.
func replace(s string, args map[string]string) string {
	if len(args) == 0 {
		return s
	}
	names := make([]string, 0, len(args))
	for k := range args {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	pairs := make([]string, 0, 2*len(names))
	for _, k := range names {
		pairs = append(pairs, ":"+k, args[k])
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// Choice is Laravel's trans_choice for the two-form "one|other" syntax: a text without "|" is
// used as it is, else the first form is used for a count of 1 in English and the second for
// any other count (Chinese has one form, the first). :count is filled from count.
func Choice(locale, key string, count int, args map[string]string) string {
	cat, ok := catalogs[locale]
	if !ok {
		locale, cat = Default, catalogs[Default]
	}
	s, ok := cat[key]
	if !ok {
		return key
	}
	if forms := strings.Split(s, "|"); len(forms) > 1 {
		s = forms[1]
		if count == 1 || strings.HasPrefix(locale, "zh") {
			s = forms[0]
		}
	}
	all := make(map[string]string, len(args)+1)
	for k, v := range args {
		all[k] = v
	}
	all["count"] = strconv.Itoa(count)
	return replace(s, all)
}

// List joins items with the locale's separator ("、" in Chinese, ", " in English), as the
// chips of several chosen options read.
func List(locale string, items []string) string {
	return strings.Join(items, T(locale, "grid.separator", nil))
}

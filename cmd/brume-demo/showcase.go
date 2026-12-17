package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// showcaseResource is 欄位示範: the fields of brume-laravel's workbench Grid 示範 form
// (GridShowcaseController) that brume-go has, under the same section titles.
type showcaseResource struct{ db *sql.DB }

// The choices of the showcase's selects, as the workbench's ShowcaseItem constants.
var (
	shippingMethods = []form.Option{{Value: "home", Label: "宅配到府"}, {Value: "store", Label: "超商取貨"}, {Value: "pickup", Label: "門市自取"}}
	deliverySlots   = []form.Option{{Value: "morning", Label: "上午（9–12 時）"}, {Value: "afternoon", Label: "下午（12–17 時）"}, {Value: "evening", Label: "晚上（17–20 時）"}}
	storeChains     = []form.Option{{Value: "seven", Label: "7-ELEVEN"}, {Value: "family", Label: "全家"}, {Value: "hilife", Label: "萊爾富"}, {Value: "ok", Label: "OK mart"}}
	showcaseBadges  = []form.Option{{Value: "new", Label: "新品"}, {Value: "hot", Label: "熱銷"}, {Value: "limited", Label: "限量"}, {Value: "eco", Label: "環保標章"}, {Value: "handmade", Label: "職人手作"}, {Value: "gift", Label: "送禮首選"}}
	showcaseBrands  = []string{"霧島生活", "森野工房", "白川器物", "港町雜貨", "山居日常", "半畝設計", "澄光燈飾", "織田布行"}
	showcaseFits    = []form.Option{{Value: "regular", Label: "標準"}, {Value: "loose", Label: "寬鬆"}}
	showcaseColors  = []form.Option{{Value: "teal", Label: "青"}, {Value: "sand", Label: "沙"}, {Value: "slate", Label: "灰"}, {Value: "rose", Label: "玫瑰"}}
)

// showcaseCategoryTree is the 相關分類 tree, ShowcaseItem::CATEGORY_TREE: id, name and parent_id (0
// for the top level).
var showcaseCategoryTree = []map[string]any{
	{"id": 1, "name": "廚房用品", "parent_id": 0},
	{"id": 2, "name": "餐具", "parent_id": 1},
	{"id": 3, "name": "杯盤", "parent_id": 2},
	{"id": 4, "name": "刀叉匙", "parent_id": 2},
	{"id": 5, "name": "烹調器具", "parent_id": 1},
	{"id": 6, "name": "居家布品", "parent_id": 0},
	{"id": 7, "name": "桌巾與餐墊", "parent_id": 6},
	{"id": 8, "name": "抱枕與毯子", "parent_id": 6},
	{"id": 9, "name": "文具", "parent_id": 0},
	{"id": 10, "name": "燈具", "parent_id": 0},
}

func (s showcaseResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(s.db, sqlsource.SQLite, "showcase_items")
}

func (showcaseResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Description("brume-go 已有的每一種表單欄位，各用一次。").
		QuickSearch("搜尋品名或貨號", "name", "sku")
	g.Column("name", "品名").Primary().Hideable(false)
	g.Column("sku", "貨號")
	g.Column("brand", "品牌")
	g.Column("updated_at", "更新時間").Hidden().
		Display(func(v any, _ source.Record) any { return minutes(v) })
	return nil
}

func (showcaseResource) Form(req *http.Request, f *form.Form) error {
	f.Tabs()
	f.Section("基本資料", func(f *form.Form) {
		f.IDField("id", "ID")
		f.Text("name", "品名").Required().MaxLength(100)
		f.Text("sku", "貨號").Required().MaxLength(50).Unique()
	})
	f.Section("媒體", func(f *form.Form) {
		f.Image("cover", "封面")
		f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(6).
			Extra(func(f *form.Form) { f.URL("link", "連結") })
		f.MultipleFile("documents", "文件").Accept("application/pdf", "text/plain").MaxFiles(5)
	})
	f.Section("其他欄位", func(f *form.Form) {
		f.Ip("server_ip", "伺服器 IP")
		f.Rate("discount_rate", "折扣率").Decimals(2).Min(0).Max(100)
		f.Slider("volume", "音量").Min(0).Max(100).Step(5)
		f.Range("weight", "重量範圍（kg）", "weight_min", "weight_max").Decimals(2)
		f.Icon("icon", "圖示")
		f.TimeRange("business_hours", "營業時間", "opens_at", "closes_at")
		f.Time("reminder_at", "提醒時間")
		f.Month("birth_month", "生日月份")
		f.Year("founded_year", "創立年份")
		f.Timezone("timezone", "時區")
		f.ButtonFunc("查看商品列表", func(rec source.Record) string {
			if rec == nil {
				return "/admin/field-showcase"
			}
			return "/admin/field-showcase?" + url.Values{"q": {fmt.Sprint(rec["sku"])}}.Encode()
		})
	})
	f.Section("結構型欄位", func(f *form.Form) {
		f.KeyValue("specs", "商品規格").KeyLabel("項目").ValueLabel("內容").MaxPairs(20).
			Help("例如材質、尺寸、產地；項目不可重複。")
		f.List("selling_points", "賣點").MaxItems(6).MaxLength(40).Help("每行一個賣點，空白行會被略過。")
		f.Table("size_chart", "尺寸表", func(f *form.Form) {
			f.Text("size", "尺寸").Required().MaxLength(10)
			f.Number("chest", "胸圍").Min(0)
			f.Number("length", "衣長").Min(0)
			f.Number("shoulder", "肩寬").Min(0)
			f.Select("fit", "版型").Options(showcaseFits...).Default("regular").
				When("loose", func(f *form.Form) { f.Text("ease", "寬鬆說明").Required().MaxLength(30) })
		}).Max(8)
		f.Select("shipping_method", "運送方式").Options(shippingMethods...).
			When("home", func(f *form.Form) { f.Select("delivery_slot", "配送時段").Options(deliverySlots...).Required() }).
			When("store", func(f *form.Form) { f.Select("store_chain", "取貨超商").Options(storeChains...).Required() }).
			When("pickup", func(f *form.Form) { f.Text("pickup_note", "自取備註").MaxLength(30) })
		categories := f.Tree("related_categories", "相關分類").Nodes(showcaseCategoryTree).Expand(false)
		if req != nil && req.URL.Query().Get("dialog") == "1" {
			categories.RemoteTree("/admin/category-options")
		}
		f.Listbox("badges", "商品標章").Options(showcaseBadges...)
		f.Autocomplete("brand", "品牌").Suggestions(showcaseBrands...).MaxLength(100)
		f.Fieldset("進階設定", func(f *form.Form) {
			f.Text("internal_code", "內部代碼").MaxLength(8)
			f.Number("warranty_months", "保固月數").Min(0).Max(60)
		}).Collapsed()
	})
	f.Section("Markdown 與地圖", func(f *form.Form) {
		f.Markdown("description_md", "商品介紹").Images().Height(280).
			Help("支援 GFM 表格與待辦清單；網頁中的 HTML 一律當成文字顯示。")
		f.Map("store", "門市位置", "store_lat", "store_lng").Help("點選地圖、拖曳標記、搜尋地名或直接輸入座標。")
	})
	f.Section("其他", func(f *form.Form) {
		f.Email("contact_email", "聯絡信箱")
		f.Mobile("contact_mobile", "聯絡手機")
		f.Tel("contact_tel", "聯絡電話").Help("市話可加分機，例如 02-2345-6789#123。")
		f.Embeds("meta", "附加資訊", func(f *form.Form) {
			f.Select("color", "顏色").Options(showcaseColors...).Default("teal")
			f.Textarea("note", "附註").MaxLength(500)
			f.Color("accent", "強調色").Alpha(true)
		})
	})
	f.Saving(func(_ context.Context, rec source.Record, _ map[string]any) (*page.Feedback, error) {
		at := now()
		if rec["id"] == nil {
			rec["created_at"] = at
		}
		rec["updated_at"] = at
		return nil, nil
	})
	return nil
}

package brume_test

import (
	"context"
	"net/http"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/source"
)

// The README's repeater, embeds and tree snippets.

func ExampleForm_Repeater() {
	_ = func(r *http.Request, f *form.Form) error {
		f.Repeater("faqs", "常見問題", func(r *form.Form) {
			r.Text("question", "問題").Required().MaxLength(120)
			r.RichText("answer", "答案").Required()
			r.Switch("pinned", "置頂")
		}).Min(1).Max(20).Distinct("question")

		// A table: one plain field per column, no layout node, upload or editor.
		f.Table("size_chart", "尺寸表", func(r *form.Form) {
			r.Select("fit", "版型").Required().Options(
				form.Option{Value: "regular", Label: "標準"},
				form.Option{Value: "loose", Label: "寬鬆"},
			)
			r.Number("chest", "胸圍").Required().Min(0)
			r.Decimal("ease", "鬆份").Decimals(1).
				ShowWhen(form.Eq(form.Row("fit"), "loose")).Required()
		}).Max(12)
		return nil
	}
}

func ExampleForm_Repeater_nested() {
	_ = func(r *http.Request, f *form.Form) error {
		f.Repeater("variants", "規格", func(r *form.Form) {
			r.Text("name", "名稱").Required()
			r.Image("photo", "圖片").Directory("variants")
			r.Embeds("price", "價格", func(e *form.Form) {
				e.Currency("list", "定價").Required()
				e.Currency("sale", "特價")
			})
			r.Repeater("stock", "庫存", func(r *form.Form) {
				r.Text("warehouse", "倉庫").Required()
				r.Number("qty", "數量").Min(0)
			}).Distinct("warehouse")
		}).Min(1)
		return nil
	}
}

func ExampleForm_Embeds() {
	_ = func(r *http.Request, f *form.Form) error {
		// One JSON column, meta: {"color": ..., "badge": ...}. The other keys stay as stored.
		f.Embeds("meta", "外觀", func(e *form.Form) {
			e.Text("color", "主色").Required()
			e.Text("badge", "標籤")
		})
		// A plain dotted field merges into the same column.
		f.Text("meta.note", "備註")
		return nil
	}
}

func ExampleField_RemoteWith() {
	_ = func(r *http.Request, f *form.Form, cities *source.OptionSource) error {
		f.Repeater("stores", "門市", func(r *form.Form) {
			r.Select("region", "地區").Options(form.Option{Value: "n", Label: "北部"})
			r.Select("city", "城市").RemoteWith(cities, map[string]form.Path{
				"region": form.Row("region"), // the same row's field
				"site":   form.Root("site"),  // a field of the form
			})
		})
		f.Text("site", "站點")
		return nil
	}
}

func ExampleForm_Tree() {
	_ = func(r *http.Request, f *form.Form) error {
		nodes := []map[string]any{
			{"id": 1, "name": "服飾", "parent_id": 0},
			{"id": 2, "name": "上衣", "parent_id": 1},
			{"id": 3, "name": "褲裝", "parent_id": 1},
		}
		f.Tree("categories", "分類").Nodes(nodes).WithParents().Expand(false)

		// Rows loaded once per request, with the request's context.
		f.Tree("regions", "地區").
			IDColumn("code").TitleColumn("title").ParentColumn("up").RootParentID(nil).
			NodesFunc(func(ctx context.Context) ([]map[string]any, error) {
				return []map[string]any{{"code": "n", "title": "北部", "up": nil}}, nil
			})
		return nil
	}
}

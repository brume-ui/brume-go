package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// orderStatuses are the order states, in order, with their label tones.
var orderStatuses = []grid.LabelOption{
	{Value: "pending", Label: "待付款", Tone: "warning"},
	{Value: "paid", Label: "已付款", Tone: "info"},
	{Value: "shipped", Label: "已出貨", Tone: "accent"},
	{Value: "completed", Label: "已完成", Tone: "success"},
	{Value: "cancelled", Label: "已取消", Tone: "danger"},
}

// orderCategories are the product categories an order is filed under.
var orderCategories = []string{"服飾", "家居", "3C 周邊", "美妝", "食品", "運動"}

func statusOptions() []grid.Option {
	opts := make([]grid.Option, 0, len(orderStatuses))
	for _, s := range orderStatuses {
		opts = append(opts, grid.Option{Value: s.Value, Label: s.Label})
	}
	return opts
}

func categoryOptions() []grid.Option {
	opts := make([]grid.Option, 0, len(orderCategories))
	for _, c := range orderCategories {
		opts = append(opts, grid.Option{Value: c, Label: c})
	}
	return opts
}

// ordersGrid is the 訂單 list: brume-laravel's workbench OrderController grid, without what
// G2 does not have yet (the remote 客戶 filter is a text filter; no 取消訂單 form, no quick
// create).
func ordersGrid(db *sql.DB) func(*http.Request, *grid.Grid) error {
	return func(r *http.Request, g *grid.Grid) error {
		src := sqlsource.New(db, sqlsource.SQLite, "orders")
		g.Description("最近半年的訂單，最新的在最上面。").
			Source(src).
			DefaultSort("created_at", true).
			QuickSearch("搜尋訂單編號或客戶", "number", "customer").
			PerPage(15, 15, 50, 100).
			Deletable().
			Exportable("")

		statuses := statusOptions()
		g.Column("number", "訂單編號").Primary().Hideable(false)
		g.Column("customer", "客戶")
		g.Column("category", "分類")
		g.Column("amount", "金額（NT$）").Width("8rem").Numeric().Sortable().
			Display(func(v any, _ source.Record) any { return numberFormat(v) }).
			ExportUsing(func(v any, _ source.Record) any { return v })
		g.Column("status", "狀態").Width("7rem").Label("", orderStatuses...).Editable(grid.SelectEditor(statuses...))
		g.Column("created_at", "建立時間").Sortable().
			Display(func(v any, _ source.Record) any { return minutes(v) })
		g.Column("updated_at", "更新時間").Hidden().
			Display(func(v any, _ source.Record) any { return minutes(v) })

		// 本月 is the month of the newest order, so the seeded demo never goes empty.
		var month sql.NullString
		if err := db.QueryRowContext(r.Context(), `SELECT substr(MAX(created_at), 1, 7) FROM orders`).Scan(&month); err != nil {
			return err
		}
		monthStart := time.Now().Format("2006-01") + "-01 00:00:00"
		if month.Valid {
			monthStart = month.String + "-01 00:00:00"
		}

		g.Filters(func(f *grid.Filters) {
			f.Equal("status", "狀態").Select(statuses...)
			f.In("category", "分類").MultipleSelect(categoryOptions()...)
			f.Like("customer", "客戶")
			f.Between("amount", "金額（NT$）").Number()
			f.Between("created_at", "建立時間").DateInput(false)
			f.Scope("this_month", "本月", source.Condition{Field: "created_at", Op: source.Gte, Value: monthStart})
			f.Selector("stage", "狀態", true, statuses...).Column("status")
		})

		ship := func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			return shipOrders(ctx, src, c.Rows)
		}
		g.RowAction("ship", "標記出貨").Icon("truck").Exposed().
			Visible(func(row source.Record) bool { return row["status"] == "paid" }).
			Handle(ship)
		// A custom ability: orders.refund decides who sees and may run it.
		g.RowAction("refund", "退款").Icon("rotate-ccw").Permission("refund").Exposed().
			Visible(func(row source.Record) bool {
				s := row["status"]
				return s == "paid" || s == "shipped" || s == "completed"
			}).
			Confirm("確定要退款？", "訂單會改成已取消。", "").
			Handle(func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
				for _, row := range c.Rows {
					note, _ := row["note"].(string) // NULL until a first note
					note = strings.TrimSpace(note + "\n已退款")
					if err := src.Update(ctx, rowKey(row), source.Record{"status": "cancelled", "note": note, "updated_at": now()}); err != nil {
						return nil, err
					}
				}
				return grid.Toast("success", "已退款").Refresh(), nil
			})
		g.RowAction("show_number", "顯示訂單編號").Icon("hash").
			Handle(func(_ context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
				return grid.Toast("info", "訂單編號："+fmt.Sprint(c.Rows[0]["number"])), nil
			})
		g.BatchAction("ship", "標記出貨").Icon("truck").
			Confirm("將 {count} 筆訂單標記為已出貨？", "只有已付款的訂單會改成已出貨，其他狀態的訂單不變。", "").
			Handle(ship)
		return nil
	}
}

// shipOrders marks the paid rows shipped and leaves the others as they are.
func shipOrders(ctx context.Context, src *sqlsource.Source, rows []source.Record) (*grid.Feedback, error) {
	var paid []source.Record
	for _, row := range rows {
		if row["status"] != "paid" {
			continue
		}
		if err := src.Update(ctx, rowKey(row), source.Record{"status": "shipped", "updated_at": now()}); err != nil {
			return nil, err
		}
		paid = append(paid, row)
	}
	message := fmt.Sprintf("%d 筆訂單已標記出貨", len(paid))
	if len(rows) == 1 && len(paid) == 1 {
		message = fmt.Sprintf("%v 已標記出貨", paid[0]["number"])
	}
	return grid.Toast("success", message).Refresh(), nil
}

// rowKey is the source key of a row read from an "id" table.
func rowKey(row source.Record) string { return fmt.Sprint(row["id"]) }

// now is the current time as the demo tables store it.
func now() string { return time.Now().Format(time.DateTime) }

// minutes shows a stored time as "2006-01-02 15:04".
func minutes(v any) any {
	switch t := v.(type) {
	case time.Time:
		return t.Format("2006-01-02 15:04")
	case string:
		if p, err := time.Parse(time.DateTime, t); err == nil {
			return p.Format("2006-01-02 15:04")
		}
	}
	return v
}

// numberFormat is PHP's number_format($n): an integer with "," between thousands.
func numberFormat(v any) any {
	n, ok := v.(int64)
	if !ok {
		return v
	}
	s := strconv.FormatInt(max(n, -n), 10)
	var b strings.Builder
	if n < 0 {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

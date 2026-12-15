package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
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

// formOptions are opts as a form select's choices.
func formOptions(opts []grid.Option) []form.Option {
	out := make([]form.Option, 0, len(opts))
	for _, o := range opts {
		out = append(out, form.Option{Value: o.Value, Label: o.Label})
	}
	return out
}

// orderResource is 訂單: brume-laravel's workbench OrderController, its list, its modal form,
// quick create and the 取消訂單 action form.
type orderResource struct{ db *sql.DB }

func (o orderResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(o.db, sqlsource.SQLite, "orders")
}

func (o orderResource) Grid(r *http.Request, g *grid.Grid) error {
	src := sqlsource.New(o.db, sqlsource.SQLite, "orders")
	g.Description("最近半年的訂單，最新的在最上面。").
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
	if err := o.db.QueryRowContext(r.Context(), `SELECT substr(MAX(created_at), 1, 7) FROM orders`).Scan(&month); err != nil {
		return err
	}
	monthStart := time.Now().Format("2006-01") + "-01 00:00:00"
	if month.Valid {
		monthStart = month.String + "-01 00:00:00"
	}

	// The 客戶 filter searches the customers on the server: one choice per customer (the view
	// order_customers keeps each one's first order).
	customers := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(o.db, sqlsource.SQLite, "order_customers"), nil
	}, "customer")
	g.Filters(func(f *grid.Filters) {
		f.Equal("status", "狀態").Select(statuses...)
		f.In("category", "分類").MultipleSelect(categoryOptions()...)
		f.Equal("customer", "客戶").RemoteSelect(customers, "customer", "customer")
		f.Between("amount", "金額（NT$）").Number()
		f.Between("created_at", "建立時間").DateInput(false)
		f.Scope("this_month", "本月", source.Condition{Field: "created_at", Op: source.Gte, Value: monthStart})
		f.Selector("stage", "狀態", true, statuses...).Column("status")
	})

	ship := func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
		return shipOrders(ctx, src, c)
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
		Confirm("確定要退款訂單 {row.number}？", "訂單會改成已取消。", "").
		Handle(func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			for i, row := range c.Rows { // Rows[i] is the row of Keys[i]
				if err := src.Update(ctx, c.Keys[i], source.Record{"status": "cancelled", "note": appendNote(row, "已退款"), "updated_at": now()}); err != nil {
					return nil, err
				}
			}
			return grid.Toast("success", "已退款").Refresh(), nil
		})
	// 取消訂單 asks for a reason first, and whether to notify the customer (on by default: the
	// dialog opens with the switch on and posts it untouched); the handler gets them validated as c.Input.
	g.RowAction("cancel", "取消訂單").
		Visible(func(row source.Record) bool { return row["status"] == "pending" || row["status"] == "paid" }).
		Form(func(f *form.Form) {
			f.Textarea("reason", "取消原因").Required().MaxLength(200)
			f.Switch("notify", "通知顧客").Default(true)
		}, "取消訂單", "取消訂單").
		Handle(func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			reason, _ := c.Input["reason"].(string)
			notify, _ := c.Input["notify"].(bool)
			for i, row := range c.Rows {
				note := appendNote(row, "取消原因："+reason)
				if notify {
					note += "\n已通知顧客"
				}
				if err := src.Update(ctx, c.Keys[i], source.Record{"status": "cancelled", "note": note, "updated_at": now()}); err != nil {
					return nil, err
				}
			}
			return grid.Toast("success", "已取消訂單").Refresh(), nil
		})
	g.RowAction("show_number", "顯示訂單編號").Icon("hash").
		Handle(func(_ context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			return grid.Toast("info", "訂單編號："+fmt.Sprint(c.Rows[0]["number"])), nil
		})
	g.BatchAction("ship", "標記出貨").Icon("truck").
		Confirm("將 {count} 筆訂單標記為已出貨？", "只有已付款的訂單會改成已出貨，其他狀態的訂單不變。", "").
		Handle(ship)

	g.QuickCreate(func(f *form.Form) {
		f.Text("customer", "客戶").Required().MaxLength(50)
		f.Currency("amount", "金額").Required().Min(0).Default(nil)
		f.Saving(stampOrder)
	})
	return nil
}

func (orderResource) Form(_ *http.Request, f *form.Form) error {
	f.Presentation("modal").RecordLabel(func(rec source.Record) string { return fmt.Sprint(rec["number"]) })
	f.Text("customer", "客戶").Required().MaxLength(50)
	f.Currency("amount", "金額").Required().Min(0).Default(nil)
	f.Select("status", "狀態").Options(formOptions(statusOptions())...).Required().Default("pending")
	f.Select("category", "分類").Options(formOptions(categoryOptions())...).Required().Default("家居")
	f.Textarea("note", "備註").MaxLength(1000)
	f.Saving(stampOrder)
	return nil
}

// stampOrder is the Order model's hooks: a new order gets its number, the 待付款 and 家居
// defaults (quick create asks for neither) and its times; a changed one its updated_at. The
// form's own values are written over these.
func stampOrder(_ context.Context, rec source.Record, _ map[string]any) (*page.Feedback, error) {
	at := now()
	if rec["id"] == nil {
		rec["number"] = "BR-" + time.Now().Format("20060102") + "-" + ulid()
		rec["status"] = "pending"
		rec["category"] = "家居"
		rec["created_at"] = at
	}
	rec["updated_at"] = at
	return nil, nil
}

// appendNote is row's note with line added on a new line (a NULL note is just line).
func appendNote(row source.Record, line string) string {
	note, _ := row["note"].(string)
	return strings.TrimSpace(note + "\n" + line)
}

// crockford is the ULID alphabet.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// ulid is a ULID: 48 bits of milliseconds and 80 random bits, 26 Crockford base32 characters.
func ulid() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (40 - 8*i))
	}
	_, _ = rand.Read(b[6:]) // crypto/rand.Read never fails
	hi := uint64(b[0])<<56 | uint64(b[1])<<48 | uint64(b[2])<<40 | uint64(b[3])<<32 |
		uint64(b[4])<<24 | uint64(b[5])<<16 | uint64(b[6])<<8 | uint64(b[7])
	lo := uint64(b[8])<<56 | uint64(b[9])<<48 | uint64(b[10])<<40 | uint64(b[11])<<32 |
		uint64(b[12])<<24 | uint64(b[13])<<16 | uint64(b[14])<<8 | uint64(b[15])
	// 128 bits as 26 five-bit digits, most significant first (the first digit has 3 bits).
	out := make([]byte, 26)
	for i := 25; i >= 0; i-- {
		out[i] = crockford[lo&31]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out)
}

// shipOrders marks the paid rows shipped and leaves the others as they are.
func shipOrders(ctx context.Context, src *sqlsource.Source, c *grid.ActionCall) (*grid.Feedback, error) {
	rows := c.Rows
	var paid []source.Record
	for i, row := range rows {
		if row["status"] != "paid" {
			continue
		}
		if err := src.Update(ctx, c.Keys[i], source.Record{"status": "shipped", "updated_at": now()}); err != nil {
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

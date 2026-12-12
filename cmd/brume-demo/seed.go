package main

import (
	"context"
	"database/sql"
	"fmt"
)

// The 訂單 and 商品 tables and their demo rows: the values brume-laravel's workbench seeds
// (DatabaseSeeder::seedOrders and CatalogSeeder), so the two demos show the same lists.
var catalogSchema = []string{
	`CREATE TABLE IF NOT EXISTS orders (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		number     TEXT NOT NULL UNIQUE,
		customer   TEXT NOT NULL,
		status     TEXT NOT NULL,
		category   TEXT NOT NULL,
		amount     INTEGER NOT NULL,
		note       TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS product_categories (
		id        INTEGER PRIMARY KEY,
		parent_id INTEGER,
		name      TEXT NOT NULL,
		position  INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS products (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		identifier   TEXT NOT NULL UNIQUE,
		name         TEXT NOT NULL,
		price        INTEGER NOT NULL,
		stock        INTEGER NOT NULL,
		barcode      TEXT,
		is_published BOOLEAN NOT NULL,
		is_bundle    BOOLEAN NOT NULL DEFAULT 0,
		category_id  INTEGER REFERENCES product_categories (id),
		cover             TEXT,
		is_preorder       BOOLEAN NOT NULL DEFAULT 0,
		preorder_ships_at DATETIME,
		preorder_note     TEXT,
		per_order_limit   INTEGER,
		total_limit       INTEGER,
		remaining_limit   INTEGER,
		sold_count        INTEGER NOT NULL DEFAULT 0,
		erp_updated_at    DATETIME,
		created_at   TIMESTAMP NOT NULL,
		updated_at   TIMESTAMP NOT NULL
	)`,
	// order_customers is one row per customer (its first order), for the 客戶 filter's choices.
	`CREATE VIEW IF NOT EXISTS order_customers AS
		SELECT MIN(id) AS id, customer FROM orders GROUP BY customer`,
	// product_category_tree is the categories in tree order: tree_path sorts parents before
	// their children (workbench's tree_path, "%06d.%010d/" per ancestor), depth counts them.
	`CREATE VIEW IF NOT EXISTS product_category_tree AS
		WITH RECURSIVE tree (id, name, depth, tree_path) AS (
			SELECT id, name, 0, printf('%06d.%010d/', position, id)
			FROM product_categories WHERE parent_id IS NULL
			UNION ALL
			SELECT c.id, c.name, t.depth + 1, t.tree_path || printf('%06d.%010d/', c.position, c.id)
			FROM product_categories c JOIN tree t ON c.parent_id = t.id
		)
		SELECT id, name, depth, tree_path FROM tree`,
}

// demoProducts is how many DEMO-nnn products are seeded; the last one is the bundle.
const demoProducts = 30

// seedOrders are the workbench's 60 orders, oldest first: one every three days up to
// 2026-10-27 18:00 (its Faker draws, seeded 20261028, written out).
var seedOrders = []struct {
	number, customer, status, category string
	amount                             int
	createdAt                          string
}{
	{"BR-20260503-001", "東門華", "completed", "美妝", 9260, "2026-05-03 18:00:00"},
	{"BR-20260506-002", "柏君宜", "completed", "運動", 1480, "2026-05-06 16:23:00"},
	{"BR-20260509-003", "夏志", "completed", "食品", 2840, "2026-05-09 14:46:00"},
	{"BR-20260512-004", "丁銘", "completed", "美妝", 6340, "2026-05-12 13:09:00"},
	{"BR-20260515-005", "逯穎", "completed", "家居", 2170, "2026-05-15 11:32:00"},
	{"BR-20260518-006", "仲孫安", "shipped", "美妝", 1400, "2026-05-18 17:55:00"},
	{"BR-20260521-007", "笪心", "shipped", "3C 周邊", 5530, "2026-05-21 16:18:00"},
	{"BR-20260524-008", "簡宏", "completed", "家居", 3120, "2026-05-24 14:41:00"},
	{"BR-20260527-009", "卞惠穎", "completed", "服飾", 1020, "2026-05-27 13:04:00"},
	{"BR-20260530-010", "白庭", "cancelled", "服飾", 8920, "2026-05-30 11:27:00"},
	{"BR-20260602-011", "井美", "completed", "服飾", 5090, "2026-06-02 17:50:00"},
	{"BR-20260605-012", "顏鈺", "completed", "3C 周邊", 8210, "2026-06-05 16:13:00"},
	{"BR-20260608-013", "公羊芬安", "completed", "家居", 5370, "2026-06-08 14:36:00"},
	{"BR-20260611-014", "米哲柏", "completed", "3C 周邊", 9320, "2026-06-11 12:59:00"},
	{"BR-20260614-015", "權承豪", "shipped", "運動", 4070, "2026-06-14 11:22:00"},
	{"BR-20260617-016", "海宇詩", "completed", "家居", 280, "2026-06-17 17:45:00"},
	{"BR-20260620-017", "赫連思淑", "completed", "3C 周邊", 4230, "2026-06-20 16:08:00"},
	{"BR-20260623-018", "戴婉婷", "completed", "食品", 4860, "2026-06-23 14:31:00"},
	{"BR-20260626-019", "況伶", "completed", "食品", 8020, "2026-06-26 12:54:00"},
	{"BR-20260629-020", "薛華淑", "completed", "美妝", 430, "2026-06-29 11:17:00"},
	{"BR-20260702-021", "紅詩欣", "completed", "食品", 9370, "2026-07-02 17:40:00"},
	{"BR-20260705-022", "暴賢", "completed", "3C 周邊", 4240, "2026-07-05 16:03:00"},
	{"BR-20260708-023", "邰怡", "cancelled", "3C 周邊", 6880, "2026-07-08 14:26:00"},
	{"BR-20260711-024", "尚哲佳", "pending", "食品", 3130, "2026-07-11 12:49:00"},
	{"BR-20260714-025", "鍾翰", "completed", "3C 周邊", 3950, "2026-07-14 11:12:00"},
	{"BR-20260717-026", "廖霖", "shipped", "服飾", 7270, "2026-07-17 17:35:00"},
	{"BR-20260720-027", "康佳霖", "shipped", "食品", 3140, "2026-07-20 15:58:00"},
	{"BR-20260723-028", "費芳", "shipped", "食品", 9340, "2026-07-23 14:21:00"},
	{"BR-20260726-029", "江廷建", "shipped", "3C 周邊", 9040, "2026-07-26 12:44:00"},
	{"BR-20260729-030", "別儀庭", "paid", "家居", 6610, "2026-07-29 11:07:00"},
	{"BR-20260801-031", "芮儀", "completed", "食品", 4900, "2026-08-01 17:30:00"},
	{"BR-20260804-032", "袁慧伶", "paid", "家居", 5360, "2026-08-04 15:53:00"},
	{"BR-20260807-033", "農柏", "pending", "3C 周邊", 2340, "2026-08-07 14:16:00"},
	{"BR-20260810-034", "哈佳", "completed", "運動", 520, "2026-08-10 12:39:00"},
	{"BR-20260813-035", "柯家萍", "shipped", "3C 周邊", 5800, "2026-08-13 11:02:00"},
	{"BR-20260816-036", "趙瑋建", "cancelled", "運動", 8690, "2026-08-16 17:25:00"},
	{"BR-20260819-037", "茅欣", "completed", "家居", 1370, "2026-08-19 15:48:00"},
	{"BR-20260822-038", "步怡", "paid", "食品", 9730, "2026-08-22 14:11:00"},
	{"BR-20260825-039", "關儀", "shipped", "運動", 5660, "2026-08-25 12:34:00"},
	{"BR-20260828-040", "蒯君", "completed", "美妝", 8700, "2026-08-28 10:57:00"},
	{"BR-20260831-041", "傅嘉惠", "cancelled", "3C 周邊", 2180, "2026-08-31 17:20:00"},
	{"BR-20260903-042", "百里萍雅", "cancelled", "食品", 120, "2026-09-03 15:43:00"},
	{"BR-20260906-043", "上官惠安", "completed", "服飾", 3260, "2026-09-06 14:06:00"},
	{"BR-20260909-044", "費慧庭", "paid", "家居", 8030, "2026-09-09 12:29:00"},
	{"BR-20260912-045", "豐偉", "cancelled", "美妝", 810, "2026-09-12 10:52:00"},
	{"BR-20260915-046", "鳳彥豪", "paid", "3C 周邊", 8830, "2026-09-15 17:15:00"},
	{"BR-20260918-047", "洪佳", "paid", "3C 周邊", 8310, "2026-09-18 15:38:00"},
	{"BR-20260921-048", "山威哲", "completed", "3C 周邊", 6310, "2026-09-21 14:01:00"},
	{"BR-20260924-049", "督翰", "paid", "3C 周邊", 9110, "2026-09-24 12:24:00"},
	{"BR-20260927-050", "花樺君", "cancelled", "運動", 1100, "2026-09-27 10:47:00"},
	{"BR-20260930-051", "籍庭", "paid", "家居", 7890, "2026-09-30 17:10:00"},
	{"BR-20261003-052", "游翰承", "pending", "服飾", 7340, "2026-10-03 15:33:00"},
	{"BR-20261006-053", "宇文心", "cancelled", "服飾", 3110, "2026-10-06 13:56:00"},
	{"BR-20261009-054", "南門家婷", "pending", "美妝", 2540, "2026-10-09 12:19:00"},
	{"BR-20261012-055", "汲華", "shipped", "家居", 9610, "2026-10-12 10:42:00"},
	{"BR-20261015-056", "陳貞", "cancelled", "美妝", 2390, "2026-10-15 17:05:00"},
	{"BR-20261018-057", "逯郁佳", "completed", "運動", 3710, "2026-10-18 15:28:00"},
	{"BR-20261021-058", "苗翰", "paid", "3C 周邊", 3880, "2026-10-21 13:51:00"},
	{"BR-20261024-059", "宋冠靜", "shipped", "服飾", 9130, "2026-10-24 12:14:00"},
	{"BR-20261027-060", "薄琪", "completed", "美妝", 3410, "2026-10-27 10:37:00"},
}

// productCategories are the workbench's 商品分類: id, parent, name, position.
var productCategories = []struct {
	id       int
	parentID any
	name     string
	position int
}{
	{1, nil, "服飾", 1},
	{2, nil, "家居", 2},
	{3, 1, "外套", 1},
}

// seedCatalog creates the 訂單 and 商品 tables and fills each empty one with the demo rows, so
// a kept database (-db) is not seeded twice. A database kept from before the forms (G3) lacks the
// 商品 form's columns: delete it and let the demo create it again.
func seedCatalog(ctx context.Context, db *sql.DB) error {
	for _, stmt := range catalogSchema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create catalog tables: %w", err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if empty, err := isEmpty(ctx, tx, "orders"); err != nil {
		return err
	} else if empty {
		for _, o := range seedOrders {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO orders (number, customer, status, category, amount, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				o.number, o.customer, o.status, o.category, o.amount, o.createdAt, o.createdAt); err != nil {
				return fmt.Errorf("seed order %s: %w", o.number, err)
			}
		}
	}

	if empty, err := isEmpty(ctx, tx, "product_categories"); err != nil {
		return err
	} else if empty {
		for _, c := range productCategories {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO product_categories (id, parent_id, name, position) VALUES (?, ?, ?, ?)`,
				c.id, c.parentID, c.name, c.position); err != nil {
				return fmt.Errorf("seed category %s: %w", c.name, err)
			}
		}
	}

	if empty, err := isEmpty(ctx, tx, "products"); err != nil {
		return err
	} else if empty {
		// CatalogSeeder::seedProducts, field for field (no cover). Every tenth product is a
		// preorder; DEMO-003 and DEMO-005 come from the ERP, with a total limit and sales.
		const at = "2026-10-27 12:00:00"
		for i := 1; i <= demoProducts; i++ {
			var category, shipsAt, preorderNote, perOrder, total, remaining, erpAt any
			if i%4 != 0 {
				category = []int{1, 2, 3}[i%3]
			}
			if i%10 == 0 {
				shipsAt, preorderNote = "2026-12-01 09:00:00", "預購商品，預計 12 月出貨"
			}
			if i%7 == 0 {
				perOrder = 3
			}
			sold := 0
			if i == 3 || i == 5 {
				total, remaining, sold, erpAt = 100, 100-i, i, at
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO products (identifier, name, price, stock, barcode, is_published, is_bundle, category_id,
					is_preorder, preorder_ships_at, preorder_note, per_order_limit, total_limit, remaining_limit,
					sold_count, erp_updated_at, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				fmt.Sprintf("DEMO-%03d", i), fmt.Sprintf("示範商品 %03d", i), 50+i*15, 100-i,
				fmt.Sprintf("471000%07d", i), i%4 != 0, i == demoProducts, category,
				i%10 == 0, shipsAt, preorderNote, perOrder, total, remaining, sold, erpAt, at, at); err != nil {
				return fmt.Errorf("seed product %d: %w", i, err)
			}
		}
	}
	return tx.Commit()
}

// isEmpty reports whether table (a constant name) has no rows.
func isEmpty(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		return false, fmt.Errorf("count %s: %w", table, err)
	}
	return n == 0, nil
}

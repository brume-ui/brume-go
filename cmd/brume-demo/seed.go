package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The 訂單, 商品, 欄位示範, 網站選單 and 首頁橫幅 tables and their demo rows: the values brume-laravel's
// workbench seeds (DatabaseSeeder::seedOrders, seedShowcaseItems, CatalogSeeder and
// OrderingSeeder), so the two demos show the same lists.
var catalogSchema = []string{
	`PRAGMA foreign_keys = ON`,
	`CREATE TABLE IF NOT EXISTS promotions (id INTEGER PRIMARY KEY,name TEXT NOT NULL,starts_at TEXT,ends_at TEXT,is_enabled BOOLEAN DEFAULT 1)`,
	`CREATE TABLE IF NOT EXISTS promotion_conditions (id INTEGER PRIMARY KEY,promotion_id INTEGER NOT NULL REFERENCES promotions ON DELETE CASCADE,amount NUMERIC NOT NULL,position INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS promotion_actions (id INTEGER PRIMARY KEY,condition_id INTEGER NOT NULL REFERENCES promotion_conditions ON DELETE CASCADE,strategy TEXT NOT NULL,choose_count INTEGER,position INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS promotion_gifts (action_id INTEGER NOT NULL REFERENCES promotion_actions ON DELETE CASCADE,product_id INTEGER NOT NULL REFERENCES products ON DELETE CASCADE,position INTEGER NOT NULL,is_limited BOOLEAN DEFAULT 0,given_limit INTEGER,deleted_at TEXT,PRIMARY KEY(action_id,product_id))`,
	`CREATE TABLE IF NOT EXISTS compositions (id INTEGER PRIMARY KEY,title TEXT NOT NULL,owner_id INTEGER REFERENCES products ON DELETE SET NULL,delivery BOOLEAN DEFAULT 0,delivery_note TEXT)`,
	`CREATE TABLE IF NOT EXISTS composition_featured (composition_id INTEGER NOT NULL REFERENCES compositions ON DELETE CASCADE,product_id INTEGER NOT NULL REFERENCES products ON DELETE CASCADE,quantity INTEGER NOT NULL,position INTEGER NOT NULL,PRIMARY KEY(composition_id,product_id))`,
	`CREATE TABLE IF NOT EXISTS composition_tiers (id INTEGER PRIMARY KEY,composition_id INTEGER NOT NULL REFERENCES compositions ON DELETE CASCADE,name TEXT NOT NULL,attachment TEXT)`,
	`CREATE TABLE IF NOT EXISTS composition_thresholds (id INTEGER PRIMARY KEY,tier_id INTEGER NOT NULL REFERENCES composition_tiers ON DELETE CASCADE,amount NUMERIC NOT NULL,gift_id INTEGER REFERENCES products ON DELETE SET NULL)`,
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
		label_color       TEXT,
		erp_note          TEXT,
		faqs              TEXT,
		description       TEXT,
		cover             TEXT,
		gallery           TEXT,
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
	// product_components is 組合內容: one row per component of a bundle, with its quantity and
	// its 0-based position (the workbench's catalog_product_components). The demo's SQLite does not
	// enforce foreign keys: the 商品 Deleted hook removes a deleted bundle's rows (the workbench's
	// cascade) and its Deleting hook keeps a product a bundle uses (the workbench's restrict).
	`CREATE TABLE IF NOT EXISTS product_components (
		bundle_id    INTEGER NOT NULL REFERENCES products (id),
		component_id INTEGER NOT NULL REFERENCES products (id),
		quantity     INTEGER NOT NULL DEFAULT 1,
		position     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (bundle_id, component_id)
	)`,
	// showcase_items is 欄位示範. Its value columns hold what the fields store: month and year as
	// integers, the rate and range bounds as decimal strings, times as "HH:mm:ss", key-value pairs
	// as a JSON object string, lists, list boxes, uploads, the table rows and the tree's ids as JSON
	// array strings, the 附加資訊 block as a JSON object string (meta: the workbench model's default
	// {"color":"teal"}), and the map point as two REAL columns (null for no point).
	`CREATE TABLE IF NOT EXISTS showcase_items (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		name            TEXT NOT NULL,
		sku             TEXT NOT NULL UNIQUE,
		cover           TEXT,
		gallery         TEXT,
		documents       TEXT,
		server_ip       TEXT,
		discount_rate   TEXT,
		volume          INTEGER,
		weight_min      TEXT,
		weight_max      TEXT,
		icon            TEXT,
		opens_at        TEXT,
		closes_at       TEXT,
		reminder_at     TEXT,
		birth_month     INTEGER,
		founded_year    INTEGER,
		timezone        TEXT,
		specs           TEXT,
		selling_points  TEXT,
		size_chart      TEXT,
		shipping_method TEXT,
		delivery_slot   TEXT,
		store_chain     TEXT,
		pickup_note     TEXT,
		related_categories TEXT,
		badges          TEXT,
		brand           TEXT,
		internal_code   TEXT,
		warranty_months INTEGER,
		contact_email   TEXT,
		contact_mobile  TEXT,
		contact_tel     TEXT,
		meta            TEXT NOT NULL DEFAULT '{"color":"teal"}',
		description_md  TEXT,
		store_lat       REAL,
		store_lng       REAL,
		created_at      TIMESTAMP NOT NULL,
		updated_at      TIMESTAMP NOT NULL
	)`,
	// captcha_demos is 驗證碼示範: one message per row.
	`CREATE TABLE IF NOT EXISTS captcha_demos (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		message    TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	// 網站選單 and 首頁橫幅 (the workbench's nav_menus and home_banners). A NULL "order" or sort
	// lists last and is numbered on the first save.
	`CREATE TABLE IF NOT EXISTS nav_menus (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		parent_id INTEGER REFERENCES nav_menus (id),
		name      TEXT NOT NULL,
		url       TEXT,
		enabled   INTEGER NOT NULL DEFAULT 1,
		"order"   INTEGER
	)`,
	`CREATE TABLE IF NOT EXISTS home_banners (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		title      TEXT NOT NULL,
		link       TEXT,
		is_active  INTEGER NOT NULL DEFAULT 0,
		sort       INTEGER,
		created_at TIMESTAMP,
		updated_at TIMESTAMP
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

// seedComponents are the 組合內容 of the seeded bundle DEMO-030: product id, quantity, position.
var seedComponents = []struct{ component, quantity, position int }{
	{1, 2, 0},
	{2, 1, 1},
}

// labelColors are the workbench's 標籤顏色 of DEMO-001 to DEMO-003.
var labelColors = map[int]string{1: "#e53935", 2: "#1e88e5", 3: "#43a047"}

// showcaseItems is how many 欄位示範 items are seeded. Items 1 to 3 carry the workbench's fixed
// values (the screenshots read item 1); the e2e suite writes items 20, 21, 30 to 38, 39 and 40.
const showcaseItems = 40

// showcaseNames are the workbench ShowcaseItemFactory's names, used in turn.
var showcaseNames = []string{"霧面馬克杯", "亞麻餐墊", "木柄湯匙", "帆布托特包", "玻璃水瓶", "陶瓷小碟", "筆記本", "黃銅書籤", "棉麻抱枕", "桌燈", "香氛蠟燭", "竹製砧板"}

// showcaseFixed are the values DatabaseSeeder::seedShowcaseItems writes on Grid 示範 items 1 to 3:
// the telephones, the small fields, the structural fields (the table rows without row keys, as the
// workbench writes them) and the Markdown and map values (item 3 has no document and no point).
var showcaseFixed = []map[string]any{
	{
		"contact_tel": "02-2345-6789#123",
		"server_ip":   "192.168.10.21", "discount_rate": "12.50", "volume": 35, "weight_min": "1.25", "weight_max": "3.50",
		"icon": "package", "opens_at": "09:00:00", "closes_at": "18:30:00", "reminder_at": "08:45:00",
		"birth_month": 3, "founded_year": 1998, "timezone": "Asia/Taipei",
		"specs":              `{"材質":"陶瓷","容量":"350 毫升","產地":"台灣"}`,
		"selling_points":     `["霧面釉不留指紋","可微波、可洗碗機","附贈木質杯墊"]`,
		"size_chart":         `[{"size":"S","chest":92,"length":64,"shoulder":40,"fit":"regular"},{"size":"M","chest":98,"length":67,"shoulder":42,"fit":"loose","ease":"下擺略寬"}]`,
		"related_categories": `["3","4"]`,
		"shipping_method":    "home", "delivery_slot": "afternoon",
		"badges": `["hot","gift"]`, "brand": "霧島生活", "internal_code": "K-0301", "warranty_months": 12,
		"description_md": showcaseMarkdown, "store_lat": 25.0339, "store_lng": 121.5645,
	},
	{
		"contact_tel": "(04)2345-6789",
		"server_ip":   "2001:db8::8a2e:370:7334", "discount_rate": "5.00", "volume": 70, "weight_min": "0.50", "weight_max": "0.50",
		"icon": "lamp", "opens_at": "22:00:00", "closes_at": "06:00:00", "reminder_at": "21:30:00",
		"birth_month": 11, "founded_year": 2005, "timezone": "Europe/Berlin",
		"specs":              `{"材質":"亞麻","尺寸":"45 × 30 公分"}`,
		"selling_points":     `["天然纖維","耐洗不縮水"]`,
		"size_chart":         `[{"size":"F","chest":0,"length":45,"shoulder":0,"fit":"regular"}]`,
		"related_categories": `["7"]`,
		"shipping_method":    "store", "store_chain": "family",
		"badges": `["eco"]`, "brand": "織田布行",
		"description_md": "亞麻桌巾，**天然纖維**，可機洗。\n", "store_lat": 22.6273, "store_lng": 120.3014,
	},
	{
		"contact_tel": "+886 2 8765 4321",
		"server_ip":   "10.0.0.5", "discount_rate": "0.00", "volume": 0, "weight_min": "10.00", "weight_max": "25.75",
		"icon": "coffee", "opens_at": "07:30:00", "closes_at": "15:00:00", "reminder_at": "07:00:00",
		"birth_month": 12, "founded_year": 2020, "timezone": "America/New_York",
		"specs": `{}`, "selling_points": `[]`, "size_chart": `[]`, "related_categories": `[]`,
		"shipping_method": "pickup", "pickup_note": "週末下午到店",
		"badges": `[]`,
	},
}

// showcaseColumns are the columns showcaseFixed may set, in insert order.
var showcaseColumns = []string{
	"contact_tel", "server_ip", "discount_rate", "volume", "weight_min", "weight_max", "icon", "opens_at",
	"closes_at", "reminder_at", "birth_month", "founded_year", "timezone", "specs", "selling_points",
	"size_chart", "shipping_method", "delivery_slot", "store_chain", "pickup_note", "related_categories", "badges", "brand", "internal_code",
	"warranty_months", "description_md", "store_lat", "store_lng",
}

// seedCatalog creates the demo tables and fills each empty one with the demo rows, so a kept
// database (-db) is not seeded twice. A database kept from before G5a lacks columns of the 商品
// form and the 欄位示範 table: delete it and let the demo create it again.
func seedCatalog(ctx context.Context, db *sql.DB) error {
	for _, stmt := range catalogSchema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create catalog tables: %w", err)
		}
	}
	for _, column := range []struct{ table, name, typ string }{{"compositions", "address", "TEXT"}, {"promotion_gifts", "already_given_count", "INTEGER NOT NULL DEFAULT 0"}} {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)", column.table, column.name).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := db.ExecContext(ctx, "ALTER TABLE "+column.table+" ADD COLUMN "+column.name+" "+column.typ); err != nil {
				return err
			}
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
			var labelColor any
			if c, ok := labelColors[i]; ok {
				labelColor = c
			}
			description, faqs, erpNote := productRichText(i)
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO products (identifier, name, label_color, description, faqs, erp_note, price, stock, barcode,
					is_published, is_bundle, category_id, is_preorder, preorder_ships_at, preorder_note,
					per_order_limit, total_limit, remaining_limit, sold_count, erp_updated_at, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				fmt.Sprintf("DEMO-%03d", i), fmt.Sprintf("示範商品 %03d", i), labelColor, description, faqs, erpNote, 50+i*15, 100-i,
				fmt.Sprintf("471000%07d", i), i%4 != 0, i == demoProducts, category,
				i%10 == 0, shipsAt, preorderNote, perOrder, total, remaining, sold, erpAt, at, at); err != nil {
				return fmt.Errorf("seed product %d: %w", i, err)
			}
		}
	}

	if empty, err := isEmpty(ctx, tx, "product_components"); err != nil {
		return err
	} else if empty {
		// CatalogSeeder: the bundle (the last product) holds DEMO-001 ×2 and DEMO-002 ×1, in that
		// order (positions 0 and 1; the workbench counts from 1).
		for _, c := range seedComponents {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO product_components (bundle_id, component_id, quantity, position) VALUES (?, ?, ?, ?)`,
				demoProducts, c.component, c.quantity, c.position); err != nil {
				return fmt.Errorf("seed bundle component %d: %w", c.component, err)
			}
		}
	}

	if empty, err := isEmpty(ctx, tx, "showcase_items"); err != nil {
		return err
	} else if empty {
		if err := seedShowcase(ctx, tx); err != nil {
			return err
		}
	}

	if empty, err := isEmpty(ctx, tx, "nav_menus"); err != nil {
		return err
	} else if empty {
		if err := seedNavMenus(ctx, tx); err != nil {
			return err
		}
	}

	if empty, err := isEmpty(ctx, tx, "home_banners"); err != nil {
		return err
	} else if empty {
		if err := seedHomeBanners(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// navMenuTree is OrderingSeeder::seedNavMenus's tree: five roots, each with its sub-menus (name and
// address; "" is no address).
var navMenuTree = []struct {
	name, url string
	children  [][2]string
}{
	{"關於我們", "", [][2]string{{"品牌故事", "/about/story"}, {"團隊介紹", "/about/team"}, {"聯絡我們", "/contact"}}},
	{"商品專區", "/shop", [][2]string{{"新品上市", "/shop/new"}, {"熱銷排行", "/shop/best"}, {"限時特價", "/shop/sale"}}},
	{"會員服務", "", [][2]string{{"會員登入", "/member/login"}, {"訂單查詢", "/member/orders"}, {"常見問題", "/help/faq"}}},
	{"最新消息", "/news", [][2]string{{"活動公告", "/news/events"}, {"媒體報導", "/news/press"}}},
	{"門市據點", "/stores", [][2]string{{"台北門市", "/stores/taipei"}, {"舊版門市地圖", ""}}},
}

// seedNavMenus writes the 18 menus: the roots take ids 1-5, their sub-menus follow from 6; the
// sub-menu without an address is the one switched off.
func seedNavMenus(ctx context.Context, tx *sql.Tx) error {
	orNull := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	childID := len(navMenuTree)
	for i, root := range navMenuTree {
		if _, err := tx.ExecContext(ctx, `INSERT INTO nav_menus (id, parent_id, name, url, enabled, "order") VALUES (?, NULL, ?, ?, 1, ?)`,
			i+1, root.name, orNull(root.url), i+1); err != nil {
			return fmt.Errorf("seed nav menu %s: %w", root.name, err)
		}
		for pos, child := range root.children {
			childID++
			if _, err := tx.ExecContext(ctx, `INSERT INTO nav_menus (id, parent_id, name, url, enabled, "order") VALUES (?, ?, ?, ?, ?, ?)`,
				childID, i+1, child[0], orNull(child[1]), child[1] != "", pos+1); err != nil {
				return fmt.Errorf("seed nav menu %s: %w", child[0], err)
			}
		}
	}
	return nil
}

// homeBanners and firstUnsortedBanner are OrderingSeeder's: 45 banners, and from the 41st on
// they have no sort value yet (they list last).
const (
	homeBanners         = 45
	firstUnsortedBanner = 41
)

// seedHomeBanners writes OrderingSeeder::seedHomeBanners's banners: 15 campaigns in three slots,
// every sixth without a link and every fourth taken down.
func seedHomeBanners(ctx context.Context, tx *sql.Tx) error {
	campaigns := []string{
		"雙 11 購物節", "週年慶全館 85 折", "新會員首購禮", "秋冬新品上市", "滿額免運專案",
		"會員日雙倍點數", "聖誕禮物提案", "跨年倒數特賣", "春季換季大會", "母親節感恩回饋",
		"夏日清涼特輯", "開學季精選", "黑色星期五", "年終出清", "品牌聯名限定",
	}
	slots := []string{"主視覺", "手機版", "側邊推薦"}
	const at = "2026-10-27 12:00:00"
	for i := 1; i <= homeBanners; i++ {
		var link, sort any
		if i%6 != 0 {
			link = fmt.Sprintf("https://shop.example.test/campaigns/%03d", i)
		}
		if i < firstUnsortedBanner {
			sort = i
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO home_banners (id, title, link, is_active, sort, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			i, campaigns[(i-1)%len(campaigns)]+"｜"+slots[(i-1)/len(campaigns)], link, i%4 != 0, sort, at, at); err != nil {
			return fmt.Errorf("seed home banner %d: %w", i, err)
		}
	}
	return nil
}

// seedShowcase writes the 欄位示範 items: a name, a SKU-nnnnn and a contact e-mail each (one a day
// up to 2026-10-27), and the fixed field values on items 1 to 3.
func seedShowcase(ctx context.Context, tx *sql.Tx) error {
	last := time.Date(2026, 10, 27, 18, 0, 0, 0, time.UTC)
	for i := 1; i <= showcaseItems; i++ {
		at := last.AddDate(0, 0, i-showcaseItems).Format(time.DateTime)
		cols := []string{"name", "sku", "contact_email", "created_at", "updated_at"}
		args := []any{showcaseNames[(i-1)%len(showcaseNames)], fmt.Sprintf("SKU-%05d", 10000+i*137), "shop@example.test", at, at}
		if i <= len(showcaseFixed) {
			for _, c := range showcaseColumns {
				if v, ok := showcaseFixed[i-1][c]; ok {
					cols, args = append(cols, c), append(args, v)
				}
			}
		}
		// The column names are the constants above, never input.
		stmt := "INSERT INTO showcase_items (" + strings.Join(cols, ", ") + ") VALUES (?" + strings.Repeat(", ?", len(cols)-1) + ")"
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			return fmt.Errorf("seed showcase item %d: %w", i, err)
		}
	}
	return nil
}

// isEmpty reports whether table (a constant name) has no rows.
func isEmpty(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		return false, fmt.Errorf("count %s: %w", table, err)
	}
	return n == 0, nil
}

// showcaseMarkdown is the 商品介紹 document of 欄位示範 item 1, as the workbench seeds it: a heading,
// a GFM table, a task list, an autolink and a strikethrough.
const showcaseMarkdown = "## 霧島手作馬克杯\n\n" +
	"每只杯子都由師傅**手工拉坯**、施釉後以 1250 度高溫燒製，*每一只的紋理都略有不同*。\n\n" +
	"| 容量 | 重量 | 適用 |\n| --- | --- | --- |\n| 350 毫升 | 320 公克 | 微波、洗碗機 |\n\n" +
	"出貨前檢查：\n\n- [x] 外觀檢查\n- [x] 容量測試\n- [ ] 禮盒包裝（需另購）\n\n" +
	"更多保養方式請見 https://example.test/care 。~~舊款釉色已停產~~"

// storefrontSampleFile is the workbench's hand-written storefront layout (headings, lists, a
// table, images, a YouTube embed), seeded raw as content migrated from an older system would be.
//
//go:embed storefront-sample.html
var storefrontSampleFile string

// storefrontSample is the sample without its trailing newline, as CatalogSeeder::storefrontSample.
func storefrontSample() string { return strings.TrimRight(storefrontSampleFile, " \t\r\n") }

// productRichText is DEMO-<i>'s seeded 商品說明, 常見問題 and ERP 備註 (CatalogSeeder::richText): the
// storefront sample on DEMO-001, 002 and 005, two FAQ rows (keys faq-<i>-1 and faq-<i>-2) on 001 and
// 002, an ERP note on the ERP rows 003 and 005. All are written unsanitised; the form cleans them
// when it reads them.
func productRichText(i int) (description, faqs, erpNote any) {
	switch i {
	case 1, 2, 5:
		description = storefrontSample()
	}
	switch i {
	case 1, 2:
		faqs = fmt.Sprintf(`[{"_brume":{"key":"faq-%[1]d-1"},"question":%[2]s,"answer":%[3]s},{"_brume":{"key":"faq-%[1]d-2"},"question":%[4]s,"answer":%[5]s}]`,
			i, jsonString("敏感肌可以使用嗎？"), jsonString("<p>可以。配方<strong>不含香精與色素</strong>，第一次使用建議先在耳後試擦。</p>"),
			jsonString("開封後可以放多久？"), jsonString("<p>開封後請於&nbsp;<b>六個月</b>&nbsp;內用完：</p>\n<ul>\n<li>放在陰涼處</li>\n<li>避免陽光直射</li>\n</ul>"))
	}
	switch i {
	case 3, 5:
		erpNote = "<p class=\"font_lv5\"><strong>ERP 出貨備註</strong>：本品由中央倉出貨。</p>\n<ul>\n<li>每箱 24 入</li>\n<li>效期標示於盒底</li>\n</ul>"
	}
	return description, faqs, erpNote
}

// jsonString is s as a JSON string literal, with <, > and & kept as they are.
func jsonString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

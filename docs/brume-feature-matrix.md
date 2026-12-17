# Brume 本機功能對照

2026-12-17。以本機工作目錄的實作為準，尚未發布。共用協定版本為 0.4.0。

| 功能 | brume-go | brume-python | brume-laravel |
| --- | --- | --- | --- |
| 前端套件 | alpha.47 | alpha.47 | alpha.47 |
| 列表與表單 | Resource、行內編輯、動作 | Resource、12 種欄位、9 種行內編輯、單筆與批次刪除 | Resource、行內編輯、動作 |
| 自訂頁、圖表 | GridLayout、Fragment、指標區間切換、表單 Widget | Dashboard | 自訂頁、元件、指標 |
| 關聯 | HasMany 多層、Pivot、Direct、BelongsTo、分區挑選、軟刪除與復原關聯 | 由主機處理 | Eloquent 關聯與挑選器 |
| 分步表單與草稿 | 分區驗證、私人目錄、30 天到期 | 尚未提供 | 分步表單與資料庫草稿 |
| 自訂前端 | React 欄位、顯示元件與一般元件註冊 | React 範本與 registry | 預編譯或 Vite |
| 資料與產生器 | SQL 資料來源、GORM 連線池轉接、brume-make | 主機回呼 | Eloquent、brume:make |
| 多後台與擴充 | 主機分別建立 Admin | 主機掛載 Router | 每個程序選一個 profile，擴充套件有版本、啟停與選單 |

## 本機驗證

從工作區根目錄執行 `brume-python/.venv/bin/python brume-go/scripts/check_brume_contracts.py`。
需要本機安裝 Python 測試依賴、Go 模組和 Laravel 的開發依賴。可用 BRUME_GO_DIR 和 BRUME_UI_DIR 指向其他工作樹。
腳本先比對四份 Schema，再以 Go、Python 和 PHP 驗證同一批 UI 正反例、Laravel 頁面樣本、Python Resource 輸出與 Go 自訂頁。
檢查涵蓋資料格式，畫面操作、權限與持久化行為仍應分別測試。

| 目錄 | 指令 |
| --- | --- |
| brume-go | `GOPROXY=off go test ./...`，地理編碼測試需可監聽本機連接埠 |
| brume-go/dbtest | `GOPROXY=off go test ./...`，不設定外部資料庫 DSN 時只跑 SQLite |
| brume-go/cmd/brume-demo | `GOPROXY=off go test ./...`，含滿額贈三層關聯寫入與讀回 |
| brume-python | `.venv/bin/python -m pytest -q`，會員示範測試需 itsdangerous |
| brume-laravel | `vendor/bin/pest --compact`，含擴充套件與多後台啟動測試 |

## 邊界

- 三個後端的本機 main 已整合這批功能。GORM 轉接使用 SQL 連線池，需另外宣告權限範圍，不會執行 ORM hooks。
- Go 示範站提供 /category-board、/promotions、/compositions。涵蓋主要存取流程，未移植 Laravel 的完整試算器、地址元件與所有贈品規則。尚未提供挑選器中再嵌入挑選器、挑選器附加欄位上傳及關聯列編輯器圖片。
- Python 的會員示範資料重啟就重設。正式主機負責持久化、交易、權限、CSRF 與密碼雜湊。進階關聯、上傳及自訂動作仍未提供。
- Laravel 多後台以獨立程序與連線隔離。套件須由主機註冊，請見 brume-laravel 專案的 `docs/app-profiles-and-extensions.md`。

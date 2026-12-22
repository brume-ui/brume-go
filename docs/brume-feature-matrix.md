# Brume 本機功能對照

2026-12-19。本機候選版 Laravel alpha.18、Go alpha.13、Python 0.1.0a6 共用協定 0.4.0，前端依鎖檔安裝 npm alpha.51（Go 為 alpha.53）。

| 功能 | brume-go | brume-python | brume-laravel |
| --- | --- | --- | --- |
| 前端套件 | alpha.53 | alpha.51 | alpha.51 |
| 列表與表單 | Resource、行內編輯、動作 | Resource、欄位與行內編輯、列與批次動作、工具列、CSV 與 XLSX（全部、當頁、已選）、排序 | Resource、行內編輯、動作 |
| 自訂頁、圖表 | GridLayout、Fragment、指標區間切換、表單 Widget | Dashboard、Page、Card、Metric | 自訂頁、元件、指標 |
| 關聯 | HasMany 多層、Pivot、Direct、BelongsTo、分區挑選、軟刪除與復原關聯 | 關聯挑選器、巢狀重複欄位、主機回呼或 SQLite 子列交易 | Eloquent 關聯與挑選器 |
| 分步表單與草稿 | 分區驗證、檔案或資料庫、暫存附件續期 | 分步、頁籤、SQLite 草稿及附件 | 分步表單與資料庫草稿 |
| 自訂前端 | React 欄位、顯示元件與一般元件註冊 | React 範本與 registry | 預編譯或 Vite |
| 資料與產生器 | SQL 資料來源、GORM 模型、brume-make 讀取 SQLite、Go struct 及 MySQL/PostgreSQL 欄位匯出，可預覽並建立 Resource、Model、Show、語系、seed、Action | 回呼、SQLite、dataclass 和 MySQL/PostgreSQL 欄位產生器 | Eloquent、brume:make 篩選與 HasMany |
| 多後台與擴充 | 獨立 Admin、擴充版本與遷移 | Router、ControlStore profile 與擴充遷移 | 啟動時指定、循序派送或獨立 PHP 程序 |
| 唯讀詳情 | DetailResource | Resource.show | HasDetail 和 ShowsDetail |
| 樹狀選擇視窗 | DialogTree | tree 加上 dialog 設定 | dialog、searchable、remoteTree |
| 管理 | 選配 SQLite、MySQL、PostgreSQL 管理員、多 guard 同 ID 隔離、主角色與附加角色、即時撤權、分層選單與路由權限、設定和操作紀錄 | 選配管理功能與獨立 profile | 內建管理功能 |

三端共用 ⌘K 或 Ctrl+K 搜尋頁面與工具列動作，日期與日期時間區間可分別開啟起訖日曆。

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

## 使用限制

- Go 的 GORM 模型轉接器在獨立模組 `integrations/gorm`，請另跑 `go test ./...`。原本的 `source/gormsource` 只借用連線池。
- Python 使用自訂回呼時，主機負責交易、關聯同步及附件保存。所有模式均須由主機整合身分驗證、授權及 CSRF。圖片與 PDF 只做檔頭及大小識別。樹狀欄位支援 independent、leaves 和 all 三種模式。
- Laravel 的動態 profile 派送需使用可信來源指定 profile。並行處理可使用 ProfileWorker，上傳需共用暫存目錄，串流需在工作逾時前完成。詳見 `brume-laravel/docs/app-profiles-and-extensions.md`。
- 三套詳情頁沿用 page 與列連結。樹狀視窗支援按完整根分支遠端搜尋與分頁。條件與視窗擴充需要相符的 renderer。

## 同一個商品促銷案例

商品金額從 2 起且小於 10 時才開放促銷備註。三端的列表、提交與資料庫查詢仍須各自套用租戶授權。金額請用數值欄位。

```go
f.Number("amount", "金額")
q := form.Root("amount")
f.Text("note", "促銷備註").Required().EnableWhen(form.All(form.Gte(q, 2), form.Lt(q, 10)))
```

```php
use Brume\Form\Conditions;
$form->number('amount', '金額');
$q = Conditions::root('amount');
$form->text('note', '促銷備註')->required()->enableWhen(Conditions::all(
    Conditions::gte($q, 2), Conditions::lt($q, 10)
));
```

```python
resource.field("amount", "金額", "number")
resource.field("note", "促銷備註", required=True,
               enable_when=("all", ("amount", "gte", 2), ("amount", "lt", 10)))
```

工作區根目錄執行 `brume-python/.venv/bin/python brume-go/scripts/check_promotions.py`。8 個判斷案例另要求 VIP 標籤。4 個寫入案例單獨測試下限，先存舊值，再切換控制欄位，核對驗證及讀回結果。Go 使用 sqlsource，Laravel 使用 FormSaver 和 Eloquent，Python 使用 SQLiteRecords。三端測試用 HTTP PUT 送出相同的 values，核對 200、422、錯誤路徑和資料庫讀回。身分使用測試主機設定。

Listbox 僅接受靜態選項。遠端分頁用關聯挑選器。快速建立及動作輸入使用 PlainFieldDef，需上傳或編輯關聯時開啟完整表單。

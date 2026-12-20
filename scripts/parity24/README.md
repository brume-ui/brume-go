# #24 三端瀏覽器驗收

在包含 brume-go、brume-laravel、brume-python 的工作區執行。先備妥 Go demo 模組快取、Go e2e/node_modules 和 Playwright Chromium、Laravel vendor 與預編譯 dist、Python .venv 的 demo 相依套件和 frontend-template/dist。全程使用本機資源。

```sh
brume-python/.venv/bin/python brume-go/scripts/parity24/prepare.py --run
```

若測試環境分開核准建置與瀏覽器監聽，先省略 --run，再於輸出的 runner 路徑執行 npm test。每次重跑從 prepare.py 開始，避免沿用上一次儲存的資料。--run 成功會清除暫存副本，分段執行或失敗時保留以便查核。

測試把測試資源裝進拋棄式副本。Laravel 的 workbench:build 只在副本執行。三個伺服器使用本機 18571–18573，不重用已啟動的服務。PARITY_DENY 檔僅在測試內切換編輯權限。使用同一份 seed.json，實際登入、點選數量升降冪、提交空欄位、跨步修改、存草稿、重載繼續填寫、返回第一步、清空巢狀貨號及修正。撤權後檢查 PUT 403，再開一頁確認列表仍為原商品，復權後重送 PUT 200，重新讀取兩步資料並確認草稿已清除。

每端輸出五張截圖與 requests.json 到 output/playwright/parity24。判準為當次三個專案都通過。缺漏的必填值可能由 UI 攔截，若送出請求應收到 422。驗收使用測試帳號，沒有更動正式角色或外部服務。

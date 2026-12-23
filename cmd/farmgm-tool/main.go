// 一次性的維運指令（Go 版新增，2026-12-21）。和網站讀同一份設定（工作目錄的 .env 與系統環境變數），啟動時檢查 Migration 版本。
//
//	farmgm-tool town-reprice          # 試算群組小鎮建造費改價的調整（不寫入）
//	farmgm-tool town-reprice -apply   # 實際調整（同一個資料庫只能執行一次，寫 admin_actions）
//	farmgm-tool boat-refund [-apply]  # 漁船 Lv.1 降價退差額（2026-12-22；同樣只能執行一次）
//	farmgm-tool growth-clawback [-notice 2026-12-23T09:00:00+08:00] [-apply]  # 12/23 生長加速出錯的回收（同樣只能執行一次）
//
// 正式環境：在 /opt/farmgm 用四個 -f 執行 `docker compose … run --rm -T web farmgm-tool town-reprice`。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"farmgm/internal/config"
	"farmgm/internal/db"
	"farmgm/internal/services"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "[失敗] %s\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || !slices.Contains([]string{"town-reprice", "boat-refund", "growth-clawback"}, args[0]) {
		return fmt.Errorf("用法：farmgm-tool town-reprice|boat-refund|growth-clawback [-apply]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	apply := fs.Bool("apply", false, "實際寫入（沒有加時只試算）")
	actor := fs.String("actor", "farmgm-tool", "寫進 admin_actions 的操作者")
	notice := fs.String("notice", "", "growth-clawback：通知玩家的時間（RFC 3339；空白 = 執行當下）")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	settings, err := config.Load(".env")
	if err != nil {
		return err
	}
	d, err := db.Open(ctx, settings.PgxDatabaseURL(), db.PoolOptions{MaxConns: 2})
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.CheckDatabase(ctx); err != nil {
		return err
	}
	svc := services.NewAdminService(d, services.Options{})
	var report any
	switch args[0] {
	case "boat-refund":
		report, err = svc.RefundBoatPriceCut(ctx, *actor, *apply)
	case "growth-clawback":
		p := services.GrowthClawbackDefaults()
		if *notice != "" {
			if p.NoticeAt, err = time.Parse(time.RFC3339, *notice); err != nil {
				return err
			}
		}
		report, err = svc.ClawbackGrowthExcess(ctx, *actor, p, *apply)
	default:
		report, err = svc.RepriceTownBuilds(ctx, *actor, *apply)
	}
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(report)
}

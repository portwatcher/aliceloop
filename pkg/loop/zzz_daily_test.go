package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type zzzDailyDriver struct {
	*zzzSimDriver
	coffee, lottery, video, rewards            bool
	promoter, tapes, recommended               bool
	ignoreClaim                                bool
	coffeeOrders, lotteryClaims, videoOpenings int
}

func (d *zzzDailyDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img, png, err := d.zzzSimDriver.Screencap(ctx)
	canvas := img.(*image.RGBA)
	if d.phase == "daily_video_setup" && d.tapes {
		for _, x := range []float64{.42, .483, .545} {
			rect, _ := bridge.PixelRect(canvas, [4]float64{x, .145, .025, .05})
			draw.Draw(canvas, rect, &image.Uniform{color.RGBA{64, 180, 255, 255}}, image.Point{}, draw.Src)
		}
	}
	if d.phase == "daily_handbook" && d.rewards {
		for _, x := range []float64{500, 682, 864, 1046} {
			rect, _ := bridge.PixelRect(canvas, [4]float64{(x + 7) / 1280, 193.0 / 720, 3.0 / 1280, 3.0 / 720})
			draw.Draw(canvas, rect, &image.Uniform{color.RGBA{61, 194, 22, 255}}, image.Point{}, draw.Src)
		}
	}
	return canvas, png, err
}

func dailyBlock(text string, x, y int) bridge.TextBlock {
	return bridge.TextBlock{Text: text, Confidence: 1, X: x, Y: y, W: 100, H: 30}
}

func (d *zzzDailyDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if rect[0] == .36 && d.phase == "daily_handbook" {
		return "训练", []bridge.TextBlock{dailyBlock("训练", 1150, 150)}, nil
	}
	if rect[0] == .18 && rect[1] == .38 { // Moving daily card row, filtered by anchor_text.
		if d.phase != "daily_handbook" {
			return "", nil, nil
		}
		var blocks []bridge.TextBlock
		for i, task := range []struct {
			title string
			done  bool
		}{{"品尝1次咖啡", d.coffee}, {"进行一次刮刮乐、占卜或抽取饼铺盲盒", d.lottery}, {"开启今日录像店经营", d.video}} {
			x := 700 + i*330
			progress := "0/1"
			button := "前往"
			if task.done {
				progress = "1/1"
				button = "已完成"
			}
			blocks = append(blocks, dailyBlock("进度："+progress, x+15, 440), dailyBlock(task.title, x, 490), dailyBlock(button, x+55, 870))
		}
		return "daily cards", blocks, nil
	}
	if rect[0] == 0 && rect[1] == .88 && (strings.HasSuffix(d.phase, "_world") || d.phase == "overworld") {
		return "快捷轮盘", nil, nil
	}
	if rect[0] != .08 || (!strings.HasPrefix(d.phase, "daily_") && d.phase != "overworld") {
		return d.zzzSimDriver.RecognizeROI(ctx, img, rect, kind)
	}
	text := ""
	var blocks []bridge.TextBlock
	switch d.phase {
	case "daily_handbook":
		text = "今日最大活跃度 日常 训练"
		blocks = []bridge.TextBlock{dailyBlock("训练", 1150, 150)}
	case "daily_coffee_menu":
		text = "来杯汀曼特调！"
		blocks = []bridge.TextBlock{dailyBlock("汀曼特调", 1100, 650)}
	case "daily_coffee_reward":
		text = "获得 电量 80 确认"
	case "daily_lottery_board":
		text = "每日可领取一次零食盲盒"
	case "daily_lottery_box":
		text = "点击盲盒，查看今天的卡片吧"
	case "daily_lottery_reward":
		text = "获得 5888 丁尼 确认"
	case "daily_video_dialogue":
		text = "查看经营状况 暂时不用"
		blocks = []bridge.TextBlock{dailyBlock("查看经营状况", 1100, 650)}
	case "daily_video_setup":
		text = "经营状况 开始营业 选择宣传员 EMPTY"
		if d.promoter {
			text = "经营状况 开始营业 额外奖励 蕾米埃尔"
		}
		blocks = []bridge.TextBlock{dailyBlock("开始营业", 1600, 960)}
	case "daily_promoter":
		text = "目标客流量 选择宣传员 确定"
		blocks = []bridge.TextBlock{dailyBlock("确定", 1600, 960)}
	case "daily_catalog":
		text = "选择匹配的录像带 推荐上架 上架"
		blocks = []bridge.TextBlock{dailyBlock("推荐上架", 1350, 960)}
	case "daily_business_confirm":
		text = "是否准备营业？ 确认"
	case "daily_business_success":
		text = "丁尼广进，生意兴隆！ 确认"
	case "daily_video_open":
		text = "经营状况 经营中"
	case "daily_activity_reward":
		text = "获得 菲林 确认"
	}
	if strings.Contains(text, "确认") {
		blocks = append(blocks, dailyBlock("确认", 900, 600))
	}
	return text, blocks, nil
}

func (d *zzzDailyDriver) KeyTap(ctx context.Context, key string) error {
	if key == "F2" && (strings.HasSuffix(d.phase, "_world") || d.phase == "overworld") {
		d.phase = "daily_handbook"
		return nil
	}
	if key == "F" {
		switch d.phase {
		case "daily_coffee_world":
			d.phase = "daily_coffee_menu"
			return nil
		case "daily_lottery_world":
			d.phase = "daily_lottery_board"
			return nil
		case "daily_video_world":
			d.phase = "daily_video_dialogue"
			return nil
		}
	}
	return d.zzzSimDriver.KeyTap(ctx, key)
}

func (d *zzzDailyDriver) Tap(ctx context.Context, x, y int) error {
	switch d.phase {
	case "daily_handbook":
		if y < 350 {
			if x > 1450 {
				if !d.ignoreClaim {
					d.rewards = true
					d.phase = "daily_activity_reward"
				}
				return nil
			}
			if !d.coffee || !d.lottery || !d.video || !d.rewards {
				return errors.New("training started before daily chores and rewards were verified")
			}
			d.phase = "handbook"
			return nil
		}
		index := (x - 700 + 100) / 330
		if index < 0 || index > 2 {
			return fmt.Errorf("wrong daily card click %d,%d", x, y)
		}
		d.phase = []string{"daily_coffee_world", "daily_lottery_world", "daily_video_world"}[index]
	case "daily_coffee_menu":
		d.coffee = true
		d.coffeeOrders++
		d.battery += 80
		d.phase = "daily_coffee_reward"
	case "daily_coffee_reward":
		d.phase = "daily_coffee_world"
	case "daily_lottery_board":
		d.phase = "daily_lottery_box"
	case "daily_lottery_box":
		d.lottery = true
		d.lotteryClaims++
		d.phase = "daily_lottery_reward"
	case "daily_lottery_reward":
		d.phase = "daily_lottery_world"
	case "daily_video_dialogue":
		d.phase = "daily_video_setup"
	case "daily_video_setup":
		if !d.promoter {
			d.phase = "daily_promoter"
		} else if !d.tapes {
			d.phase = "daily_catalog"
		} else {
			d.phase = "daily_business_confirm"
		}
	case "daily_promoter":
		d.promoter = true
		d.phase = "daily_video_setup"
	case "daily_catalog":
		d.tapes = true
		d.recommended = true
		d.phase = "daily_video_setup"
	case "daily_business_confirm":
		d.video = true
		d.videoOpenings++
		d.phase = "daily_business_success"
	case "daily_business_success":
		d.phase = "daily_video_open"
	case "daily_video_open":
		d.phase = "daily_video_world"
	case "daily_activity_reward":
		d.phase = "daily_handbook"
	default:
		return d.zzzSimDriver.Tap(ctx, x, y)
	}
	return nil
}

func TestZZZFullDailyRoutineAndActivityRewards(t *testing.T) {
	for _, alreadyDone := range []bool{false, true} {
		r, err := recipe.Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		d := &zzzDailyDriver{zzzSimDriver: &zzzSimDriver{Driver: sim.New(nil, 4), phase: "overworld", battery: 5, stageCost: 100, random: true}, coffee: alreadyDone, lottery: alreadyDone, video: alreadyDone, rewards: alreadyDone}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 120}).Run(context.Background())
		if err != nil || !res.Completed || res.StagesCompleted != len(r.Stages) {
			t.Fatalf("daily failed: %+v err=%v phase=%s", res, err, d.phase)
		}
		if !d.coffee || !d.lottery || !d.video || !d.rewards || d.battery >= 20 {
			t.Fatalf("incomplete daily: %+v", d)
		}
		if alreadyDone && (d.coffeeOrders != 0 || d.lotteryClaims != 0 || d.videoOpenings != 0) {
			t.Fatal("repeated completed daily purchases")
		}
		if !alreadyDone && (!d.recommended || d.coffeeOrders != 1 || d.lotteryClaims != 1 || d.videoOpenings != 1) {
			t.Fatal("fresh daily did not use recommendations exactly once")
		}
	}
}

func TestZZZCannotFinishOrSpendBatteryWithUnclaimedActivity(t *testing.T) {
	r, err := recipe.Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := &zzzDailyDriver{zzzSimDriver: &zzzSimDriver{Driver: sim.New(nil, 4), phase: "overworld", battery: 240, stageCost: 100}, coffee: true, lottery: true, video: true, ignoreClaim: true}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 25}).Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || res.Completed || d.deployed != 0 || d.rewards {
		t.Fatalf("unclaimed activity was skipped: %+v err=%v deployed=%d", res, err, d.deployed)
	}
}

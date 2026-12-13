package asset

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

var hostInspectionScheduleCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func BuildHostInspectionScheduleCronExpr(req HostInspectionScheduleRequest) (string, error) {
	scheduleType := strings.TrimSpace(req.ScheduleType)
	switch scheduleType {
	case HostInspectionScheduleTypeDaily:
		hour, minute, err := parseHostInspectionScheduleTime(req.ScheduleTime)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d * * *", minute, hour), nil
	case HostInspectionScheduleTypeWeekly:
		hour, minute, err := parseHostInspectionScheduleTime(req.ScheduleTime)
		if err != nil {
			return "", err
		}
		weekdays, err := normalizeHostInspectionWeekdays(req.Weekdays)
		if err != nil {
			return "", err
		}
		parts := make([]string, 0, len(weekdays))
		for _, item := range weekdays {
			parts = append(parts, strconv.Itoa(item))
		}
		return fmt.Sprintf("%d %d * * %s", minute, hour, strings.Join(parts, ",")), nil
	case HostInspectionScheduleTypeCron:
		expr := strings.TrimSpace(req.CronExpr)
		if expr == "" {
			return "", fmt.Errorf("Cron 表达式不能为空")
		}
		if _, err := hostInspectionScheduleCronParser.Parse(expr); err != nil {
			return "", fmt.Errorf("Cron 表达式无效: %w", err)
		}
		return expr, nil
	default:
		return "", fmt.Errorf("不支持的调度类型: %s", scheduleType)
	}
}

func NextHostInspectionScheduleRunAt(schedule *HostInspectionSchedule, from time.Time) (time.Time, error) {
	if schedule == nil {
		return time.Time{}, fmt.Errorf("定时巡检任务为空")
	}
	loc, err := loadHostInspectionScheduleLocation(schedule.Timezone)
	if err != nil {
		return time.Time{}, err
	}
	cronSchedule, err := hostInspectionScheduleCronParser.Parse(strings.TrimSpace(schedule.CronExpr))
	if err != nil {
		return time.Time{}, fmt.Errorf("Cron 表达式无效: %w", err)
	}
	return cronSchedule.Next(from.In(loc)).UTC(), nil
}

func loadHostInspectionScheduleLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("时区无效: %s", name)
	}
	return loc, nil
}

func parseHostInspectionScheduleTime(value string) (int, int, error) {
	value = strings.TrimSpace(value)
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("执行时间必须是 HH:mm 格式")
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("执行小时必须在 0 到 23 之间")
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("执行分钟必须在 0 到 59 之间")
	}
	return hour, minute, nil
}

func normalizeHostInspectionWeekdays(values []int) ([]int, error) {
	seen := make(map[int]struct{}, len(values))
	result := make([]int, 0, len(values))
	for _, value := range values {
		if value < 0 || value > 6 {
			return nil, fmt.Errorf("星期值必须在 0 到 6 之间")
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("每周巡检至少选择一天")
	}
	sort.Ints(result)
	return result, nil
}

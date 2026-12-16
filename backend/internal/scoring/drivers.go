package scoring

import (
	"math"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Calibration of the usual ranges shown on day detail (D437).
const (
	DriverWindowDays     = 30
	DriverMinimumDays    = 14
	DriverLowPercentile  = 0.2
	DriverHighPercentile = 0.8
)

// Drivers compares the stored values with their own preceding calendar days.
func Drivers(day string, rows []store.DriverDay) []model.Driver {
	out := make([]model.Driver, 0, 5)
	today, err := time.Parse(dayLayout, day)
	if err != nil {
		return out
	}
	var current, previous store.DriverDay
	yesterday := today.AddDate(0, 0, -1)
	previousDay := yesterday.Format(dayLayout)
	for _, row := range rows {
		switch row.Day {
		case day:
			current = row
		case previousDay:
			previous = row
		}
	}

	add := func(metric, unit string, valueDay time.Time, value float64, allowZero bool, scale float64, historyValue func(store.DriverDay) float64) {
		usable := func(v float64) bool {
			return !math.IsInf(v, 0) && (v > 0 || (allowZero && v == 0))
		}
		if !usable(value) {
			return
		}
		start, end := valueDay.AddDate(0, 0, -DriverWindowDays).Format(dayLayout), valueDay.Format(dayLayout)
		window := make([]float64, 0, DriverWindowDays)
		for _, row := range rows {
			if row.Day >= start && row.Day < end {
				if v := historyValue(row); usable(v) {
					window = append(window, v)
				}
			}
		}
		out = append(out, usualDriver(metric, unit, value, scale, window))
	}

	add(model.DriverMetricHRV, model.DriverUnitMS, today, driverNumber(current.HRV), false, 1, func(row store.DriverDay) float64 {
		if row.HRVMetric != current.HRVMetric {
			return -1
		}
		return driverNumber(row.HRV)
	})
	restingHR := func(row store.DriverDay) float64 {
		if row.RHRCarried {
			return -1
		}
		return driverNumber(row.RHR)
	}
	add(model.DriverMetricRHR, model.DriverUnitBPM, today, restingHR(current), false, 1, restingHR)
	add(model.DriverMetricSleepPerformance, model.DriverUnitPercent, today, driverNumber(current.SleepPerformance), true, 1, func(row store.DriverDay) float64 {
		if row.SleepInBedOnly {
			return -1
		}
		return driverNumber(row.SleepPerformance)
	})
	add(model.DriverMetricStrainPreviousDay, model.DriverUnitStrain, yesterday, driverNumber(previous.Strain), true, 10, func(row store.DriverDay) float64 {
		return driverNumber(row.Strain)
	})
	add(model.DriverMetricRespRate, model.DriverUnitPerMin, today, driverNumber(current.RespRate), false, 10, func(row store.DriverDay) float64 {
		return driverNumber(row.RespRate)
	})
	return out
}

// A negative sentinel lets missing readings use the same filter as invalid ones.
func driverNumber[T int | float64](value *T) float64 {
	if value == nil {
		return -1
	}
	return float64(*value)
}

func usualDriver(metric, unit string, value, scale float64, window []float64) model.Driver {
	round := func(v float64) float64 {
		// Snap away floating-point noise around exact half ties before display rounding.
		return math.Round(math.Round(v*scale*1e6)/1e6) / scale
	}
	driver := model.Driver{Metric: metric, Unit: unit, Value: round(value)}
	if len(window) < DriverMinimumDays {
		return driver
	}
	slices.Sort(window)
	usual := model.DriverUsual{
		Low:  round(driverPercentile(window, DriverLowPercentile)),
		High: round(driverPercentile(window, DriverHighPercentile)),
		Days: len(window),
	}
	position := model.DriverPositionWithin
	switch {
	case driver.Value < usual.Low:
		position = model.DriverPositionBelow
	case driver.Value > usual.High:
		position = model.DriverPositionAbove
	}
	driver.Usual, driver.Position = &usual, &position
	return driver
}

// driverPercentile interpolates on sorted values using Hyndman–Fan type 7.
func driverPercentile(sorted []float64, p float64) float64 {
	h := float64(len(sorted)-1) * p
	i := int(h)
	return sorted[i] + (h-float64(i))*(sorted[min(i+1, len(sorted)-1)]-sorted[i])
}

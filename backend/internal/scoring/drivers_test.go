package scoring

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const driverTestDay = "2026-12-31"

func TestDriversGolden(t *testing.T) {
	var rows []store.DriverDay
	for i := 30; i >= 0; i-- {
		rows = append(rows, store.DriverDay{
			Day: fmt.Sprintf("2026-12-%02d", i+1), HRV: ptrTo(41.0 + float64(i)), HRVMetric: "sdnn",
			RHR: ptrTo(51.0 + float64(i)), SleepPerformance: ptrTo(61 + i),
			Strain: ptrTo(float64(i+1) / 2), RespRate: ptrTo(10.1 + float64(i)/10),
		})
	}
	rows[0].HRV, rows[0].RHR = ptrTo(64.49), ptrTo(55.5)
	rows[0].SleepPerformance, rows[0].RespRate = ptrTo(92), ptrTo(12.45)
	rows[1].Strain = ptrTo(10.25)
	rows = append(rows, store.DriverDay{Day: "2026-11-30", Strain: ptrTo(0.0)})

	checkDrivers(t, rows, []model.Driver{
		{Metric: "hrv", Value: 64, Unit: "ms", Usual: &model.DriverUsual{Low: 47, High: 64, Days: 30}, Position: ptrTo("within")},
		{Metric: "rhr", Value: 56, Unit: "bpm", Usual: &model.DriverUsual{Low: 57, High: 74, Days: 30}, Position: ptrTo("below")},
		{Metric: "sleep_performance", Value: 92, Unit: "percent", Usual: &model.DriverUsual{Low: 67, High: 84, Days: 30}, Position: ptrTo("above")},
		{Metric: "strain_previous_day", Value: 10.3, Unit: "strain", Usual: &model.DriverUsual{Low: 2.9, High: 11.6, Days: 30}, Position: ptrTo("within")},
		{Metric: "resp_rate", Value: 12.5, Unit: "per_min", Usual: &model.DriverUsual{Low: 10.7, High: 12.4, Days: 30}, Position: ptrTo("above")},
	})
}

func TestDriverPercentileType7(t *testing.T) {
	if DriverWindowDays != 30 || DriverMinimumDays != 14 || DriverLowPercentile != 0.2 || DriverHighPercentile != 0.8 {
		t.Fatal("driver calibration changed")
	}
	values := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, tt := range []struct{ p, want float64 }{{DriverLowPercentile, 2.8}, {DriverHighPercentile, 8.2}} {
		if got := driverPercentile(values, tt.p); math.Abs(got-tt.want) > 1e-12 {
			t.Errorf("percentile %v = %v, want %v", tt.p, got, tt.want)
		}
	}
}

func TestDriversRoundInterpolatedHalfAwayFromZero(t *testing.T) {
	rows := []store.DriverDay{{Day: driverTestDay, HRV: ptrTo(127.0), HRVMetric: "sdnn"}}
	values := []float64{124.7, 124.7, 124.7, 128.2, 130, 130, 130, 130, 130, 130, 130, 130, 130, 130, 130}
	for i, value := range values {
		rows = append(rows, store.DriverDay{Day: fmt.Sprintf("2026-12-%02d", i+1), HRV: ptrTo(value), HRVMetric: "sdnn"})
	}
	checkDrivers(t, rows, []model.Driver{{
		Metric: "hrv", Value: 127, Unit: "ms",
		Usual: &model.DriverUsual{Low: 128, High: 130, Days: 15}, Position: ptrTo("below"),
	}})
}

func TestDriversRoundGenuineSubHalfDown(t *testing.T) {
	rows := []store.DriverDay{{Day: driverTestDay, HRV: ptrTo(127.4999999), HRVMetric: "sdnn"}}
	checkDrivers(t, rows, []model.Driver{{Metric: "hrv", Value: 127, Unit: "ms"}})
}

func TestDriversLargeFiniteValueMarshals(t *testing.T) {
	rows := []store.DriverDay{{Day: driverTestDay, RespRate: ptrTo(1e303)}}
	drivers := Drivers(driverTestDay, rows)
	if len(drivers) != 1 {
		t.Fatalf("got %d drivers, want 1", len(drivers))
	}
	if value := drivers[0].Value; math.IsInf(value, 0) || math.IsNaN(value) {
		t.Errorf("driver value = %v, want finite", value)
	}
	if _, err := json.Marshal(drivers); err != nil {
		t.Errorf("marshal drivers: %v", err)
	}
}

func TestDriversMinimumHistoryAndCalendarWindow(t *testing.T) {
	rows := []store.DriverDay{
		{Day: driverTestDay, RespRate: ptrTo(14.2)},
		{Day: "2026-11-30", RespRate: ptrTo(20.0)},
		{Day: "2027-01-01", RespRate: ptrTo(20.0)},
		{Day: "2026-12-30", RespRate: ptrTo(0.0)},
		{Day: "2026-12-29", RespRate: ptrTo(-1.0)},
	}
	for i := 1; i <= 13; i++ {
		rows = append(rows, store.DriverDay{Day: fmt.Sprintf("2026-12-%02d", i), RespRate: ptrTo(14.0)})
	}
	checkDrivers(t, rows, []model.Driver{{Metric: "resp_rate", Value: 14.2, Unit: "per_min"}})
	rows = append(rows, store.DriverDay{Day: "2026-12-14", RespRate: ptrTo(14.0)})
	checkDrivers(t, rows, []model.Driver{{
		Metric: "resp_rate", Value: 14.2, Unit: "per_min", Usual: &model.DriverUsual{Low: 14, High: 14, Days: 14}, Position: ptrTo("above"),
	}})
}

func TestDriversHRVUsesTodaysMetric(t *testing.T) {
	for _, tt := range []struct{ today, other string }{{"sdnn", "rmssd"}, {"rmssd", "sdnn"}} {
		t.Run(tt.today, func(t *testing.T) {
			rows := []store.DriverDay{
				{Day: driverTestDay, HRV: ptrTo(62.0), HRVMetric: tt.today},
				{Day: "2026-12-30", HRV: ptrTo(99.0), HRVMetric: tt.other},
				{Day: "2026-12-29", HRV: ptrTo(0.0), HRVMetric: tt.today},
			}
			for i := 1; i <= 14; i++ {
				rows = append(rows, store.DriverDay{Day: fmt.Sprintf("2026-12-%02d", i), HRV: ptrTo(62.0), HRVMetric: tt.today})
			}
			checkDrivers(t, rows, []model.Driver{{
				Metric: "hrv", Value: 62, Unit: "ms", Usual: &model.DriverUsual{Low: 62, High: 62, Days: 14}, Position: ptrTo("within"),
			}})
		})
	}
}

func TestDriversCarriedRHRAndEstimatedSleep(t *testing.T) {
	rows := []store.DriverDay{
		{Day: driverTestDay, RHR: ptrTo(53.0), RHRCarried: true, SleepPerformance: ptrTo(0), SleepInBedOnly: true},
		{Day: "2026-12-30", RHR: ptrTo(45.0), RHRCarried: true, SleepPerformance: ptrTo(99), SleepInBedOnly: true},
		{Day: "2026-12-29", RHR: ptrTo(0.0), SleepPerformance: ptrTo(-1)},
		{Day: "2026-12-28", RHR: ptrTo(53.0), SleepPerformance: ptrTo(0)},
	}
	for i := 1; i <= 13; i++ {
		rows = append(rows, store.DriverDay{Day: fmt.Sprintf("2026-12-%02d", i), RHR: ptrTo(53.0), SleepPerformance: ptrTo(80)})
	}
	sleep := model.Driver{
		Metric: "sleep_performance", Value: 0, Unit: "percent", Usual: &model.DriverUsual{Low: 80, High: 80, Days: 14}, Position: ptrTo("below"),
	}
	checkDrivers(t, rows, []model.Driver{sleep})
	rows[0].RHRCarried = false
	checkDrivers(t, rows, []model.Driver{
		{Metric: "rhr", Value: 53, Unit: "bpm", Usual: &model.DriverUsual{Low: 53, High: 53, Days: 14}, Position: ptrTo("within")},
		sleep,
	})
}

func TestDriversPreviousStrainWithoutToday(t *testing.T) {
	rows := []store.DriverDay{
		{Day: "2026-12-30", Strain: ptrTo(0.0), HRV: ptrTo(62.0), RHR: ptrTo(52.0), RespRate: ptrTo(14.0), SleepPerformance: ptrTo(80)},
		{Day: "2026-12-29", Strain: ptrTo(14.0)},
		{Day: "2026-11-30", Strain: ptrTo(1.0)},
		{Day: "2026-11-29", Strain: ptrTo(21.0)},
		{Day: "2026-12-28", Strain: ptrTo(-1.0)},
	}
	for i := 1; i <= 12; i++ {
		rows = append(rows, store.DriverDay{Day: fmt.Sprintf("2026-12-%02d", i), Strain: ptrTo(float64(i + 1))})
	}
	checkDrivers(t, rows, []model.Driver{{
		Metric: "strain_previous_day", Value: 0, Unit: "strain", Usual: &model.DriverUsual{Low: 3.6, High: 11.4, Days: 14}, Position: ptrTo("below"),
	}})
}

func TestDriversEmpty(t *testing.T) {
	checkDrivers(t, nil, []model.Driver{})
	checkDrivers(t, []store.DriverDay{
		{Day: driverTestDay, HRV: ptrTo(0.0), RHR: ptrTo(-1.0), SleepPerformance: ptrTo(-1), RespRate: ptrTo(0.0), Strain: ptrTo(10.0)},
		{Day: "2026-12-30", Strain: ptrTo(-1.0)},
	}, []model.Driver{})
}

func checkDrivers(t *testing.T, rows []store.DriverDay, want []model.Driver) {
	t.Helper()
	got := Drivers(driverTestDay, rows)
	if !reflect.DeepEqual(got, want) {
		if len(got) != len(want) || (got == nil) != (want == nil) {
			t.Fatalf("Drivers = %#v, want %#v", got, want)
		}
		for i := range want {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Errorf("driver %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}

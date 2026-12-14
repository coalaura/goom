package gui

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

type target struct {
	x, y float32
	want action
}

func TestDashboardActions(t *testing.T) {
	view, err := newDashboard("dev")
	if err != nil {
		t.Fatal(err)
	}

	view.apply(state{service: serviceState{title: "Service running", action: pause, uninstall: true}, memory: usage(384<<30, 640<<30)}, nil)

	if view.committed != "384 of 640 GiB committed" || view.percentage != "60%" {
		t.Fatalf("unexpected commitment: %s (%s)", view.committed, view.percentage)
	}

	view.dark = true
	checkTargets(t, view, image.Pt(1188, 897), target{490, 158, pause}, target{1100, 159, notifications}, target{1060, 330, logs}, target{1075, 850, uninstall})
	view.dark = false
	view.service.action = resume
	checkTargets(t, view, image.Pt(612, 1081), target{485, 159, resume}, target{544, 343, notifications}, target{509, 512, logs}, target{507, 1035, uninstall})
	view.service.waiting = true
	checkTargets(t, view, image.Pt(612, 1081), target{485, 159, none})
}

func checkTargets(t *testing.T, view *dashboard, size image.Point, targets ...target) {
	t.Helper()

	var (
		router     input.Router
		operations op.Ops
	)

	frame := func() action {
		operations.Reset()

		context := layout.Context{
			Ops:         &operations,
			Source:      router.Source(),
			Constraints: layout.Exact(size),
			Metric:      unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5},
		}

		command := view.layout(context)
		router.Frame(&operations)

		return command
	}

	frame()

	for _, point := range targets {
		position := f32.Pt(point.x, point.y)
		router.Queue(pointer.Event{Kind: pointer.Press, Position: position, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: position})

		got := frame()
		if got != point.want {
			t.Errorf("window %v, click %v: got action %d, want %d", size, position, got, point.want)
		}
	}
}

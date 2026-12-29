package app

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestDeliveryRequiresCurrentDecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		ctx := t.Context()
		p := preview(t, a, "1")
		permissions, err := a.Permissions()
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := a.Archives(ctx)
		if err != nil {
			t.Fatal(err)
		}
		choices, err := a.Directories(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range []any{permissions, catalog, choices, p} {
			if err := a.ConfirmDelivery(ctx, v); err != nil {
				t.Fatal("许可未变应允许交付", err)
			}
		}
		if err := a.ConfirmDelivery(ctx, 1); !errors.Is(err, ErrDenied) {
			t.Fatal("允许未知对象")
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := a.ConfirmDelivery(cancelled, catalog); !errors.Is(err, context.Canceled) {
			t.Fatal("断连后仍允许交付")
		}
		next := preview(t, a, "2")
		for _, v := range []any{permissions, catalog, choices} {
			if err := a.ConfirmDelivery(ctx, v); !errors.Is(err, ErrDenied) {
				t.Fatal("权限修订变化后仍允许交付旧结果")
			}
		}
		if err := a.ConfirmDelivery(ctx, p); err != nil {
			t.Fatal("独立预检被其他决定中断")
		}
		until, err := a.Permissions()
		if err != nil || len(until.Grants) != 2 {
			t.Fatal("未保留临时许可")
		}
		time.Sleep(16 * time.Minute)
		if err := a.ConfirmDelivery(ctx, until); !errors.Is(err, ErrDenied) {
			t.Fatal("到期不增加修订，旧权限清单仍可交付")
		}
		if err := a.ConfirmDelivery(ctx, next); !errors.Is(err, ErrExpired) {
			t.Fatal("已过期的预检仍可交付")
		}
		a.Stop()
		if err := a.ConfirmDelivery(ctx, p); !errors.Is(err, ErrStopped) {
			t.Fatal("停服仍可交付")
		}
	})
}

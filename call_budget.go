package main

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

const maxCallLimit = 200

var errCallLimit = errors.New("görev çağrı sınırı doldu")

func parseCallLimit(value string) (int, error) {
	n, e := strconv.Atoi(value)
	if e != nil || n < 0 || n > maxCallLimit || strconv.Itoa(n) != value {
		return 0, fmt.Errorf("çağrı sınırı 0–%d olmalı. 0 sınırsızdır", maxCallLimit)
	}
	return n, nil
}

func budgetError(t *taskItem, b *board) error {
	if t.Delegate != nil {
		if e := t.Delegate.allowed(b); e != nil {
			return e
		}
		if t.ModelCalls >= t.Delegate.Limit {
			return fmt.Errorf("%w (%d/%d) • devir bütçesi", errCallLimit, t.ModelCalls, t.Delegate.Limit)
		}
	}
	if b.CallLimit > 0 && t.ModelCalls >= b.CallLimit {
		return fmt.Errorf("%w (%d/%d). Proje ayarında sınırı artırın ve neon kuyruk surdur %s ile devam edin", errCallLimit, t.ModelCalls, b.CallLimit, t.ID)
	}
	return nil
}

// This caps Neon dispatch attempts, not tokens or the provider's internal
// inference count. Reserve under the same lock as the durable counter before
// launching a worker, including retries caused by account switches.
func (a *App) reserveCall(role string) error {
	if a.flow == nil || a.flow.id == "" {
		return nil
	}
	if err := lifetime.Err(); err != nil {
		return err
	}
	return a.alter(func(b *board) error {
		t := b.find(a.flow.id)
		if t == nil || t.Owner == "" || b.Blocked {
			return errors.New("etkin görev yok veya proje otomasyonu kapalı")
		}
		if e := budgetError(t, b); e != nil {
			return e
		}
		if a.nightReserve != nil {
			if err := a.nightReserve(); err != nil {
				return err
			}
		}
		if t.CallsByRole == nil {
			t.CallsByRole = make(map[string]int)
		}
		t.ModelCalls++
		t.CallsByRole[role]++
		t.When = time.Now().UnixMilli()
		return nil
	})
}

func (a *App) invokeAgent(agent swarmAgent, role, task string) (string, error) {
	if agent == nil {
		return "", errors.New("model bağlantısı yok")
	}
	if err := checkPromptSize(task); err != nil {
		return "", err
	}
	if err := a.reserveCall(role); err != nil {
		return "", err
	}
	return agent(a, role, task)
}

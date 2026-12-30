package collector

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/store"
)

type cardStore interface {
	GPUCardName(key string) (name string, ok bool, err error)
	MergeGPUCard(from, to string) error
	DeleteGPUCard(key string) error
}

const mergeRetry = time.Minute

type cardIdentity struct {
	at    map[string]string
	retry time.Time
}

func (c *Collector) identifyCards(gpus []gpu.GPU, now time.Time) []gpu.GPU {
	if len(gpus) == 0 {
		return gpus
	}
	if c.cards.at == nil {
		c.cards.at = map[string]string{}
	}
	out := make([]gpu.GPU, 0, len(gpus))
	for _, g := range gpus {
		place, id := g.Key, g.CardID()
		switch {
		case id != "":
			if c.cards.at[place] != id && !now.Before(c.cards.retry) {
				if err := c.adoptPlace(place, id, g.Name); err != nil {
					log.Printf("merge gpu card %s into %s: %v", place, id, err)
					c.cards.retry = now.Add(mergeRetry)
				} else {
					c.cards.at[place] = id
				}
			}
			g.Key = id
		case g.HasMetrics():
			delete(c.cards.at, place)
		case c.cards.at[place] != "":
			g.Key = c.cards.at[place]
		}
		i := slices.IndexFunc(out, func(o gpu.GPU) bool { return o.Key == g.Key })
		switch {
		case i < 0:
			out = append(out, g)
		case out[i].Watts == nil && g.Watts != nil, !out[i].HasMetrics() && g.HasMetrics():
			out[i] = g
		}
	}
	return out
}

func (c *Collector) adoptPlace(place, id, name string) error {
	st, ok := c.store.(cardStore)
	if !ok {
		return nil
	}
	old, ok, err := st.GPUCardName(place)
	if err != nil || !ok || old != name {
		return err
	}
	return c.joinCards(st, place, id, name)
}

func (c *Collector) joinCards(st cardStore, from, to, name string) error {
	if err := c.settings.RenameGPUCard(from, to); err != nil {
		return err
	}
	if err := c.exclusive(func() error { return st.MergeGPUCard(from, to) }); err != nil {
		return err
	}
	log.Printf("gpu card %s (%s): history of %s joined", to, name, from)
	return nil
}

func (c *Collector) exclusive(fn func() error) error {
	if c.meter == nil {
		return fn()
	}
	return c.meter.Exclusive(fn)
}

func (c *Collector) offlineCard(key string) (cardStore, string, error) {
	st, ok := c.store.(cardStore)
	if !ok {
		return nil, "", store.ErrGPUCardNotFound
	}
	if slices.ContainsFunc(c.Current().GPUs, func(g gpu.GPU) bool { return g.Key == key }) {
		return nil, "", store.ErrGPUCardOnline
	}
	name, ok, err := st.GPUCardName(key)
	if err == nil && !ok {
		err = store.ErrGPUCardNotFound
	}
	return st, name, err
}

func (c *Collector) MergeGPUCard(key, into string) error {
	st, name, err := c.offlineCard(key)
	if err != nil {
		return err
	}
	target, ok, err := st.GPUCardName(into)
	switch {
	case err != nil:
		return err
	case !ok || into == key:
		return store.ErrGPUCardNotFound
	case target != name:
		return store.ErrGPUCardsDiffer
	}
	return c.joinCards(st, key, into, name)
}

func (c *Collector) RemoveGPUCard(key string) error {
	st, name, err := c.offlineCard(key)
	if _, saved := c.settings.Get().GPUCards[key]; saved && errors.Is(err, store.ErrGPUCardNotFound) {
		return c.settings.ForgetGPUCard(key)
	}
	if err != nil {
		return err
	}
	if err := c.settings.ForgetGPUCard(key); err != nil {
		return err
	}
	if err := c.exclusive(func() error { return st.DeleteGPUCard(key) }); err != nil {
		return err
	}
	log.Printf("gpu card %s (%s) removed", key, name)
	return nil
}

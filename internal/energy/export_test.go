package energy

import "time"

func SetClock(m *Meter, now func() time.Time) { m.now = now }

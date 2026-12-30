package update

func Lock(string) (unlock func(), err error) { return func() {}, nil }

func OnlyInstance(string) bool { return true }

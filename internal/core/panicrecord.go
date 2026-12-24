package core

// RecordPanic, when set by the command, records a panic in a background
// goroutine (busboy 0.8 last-error record). Call it with defer at the top of
// a goroutine; it records and then raises the panic again, so the crash is
// exactly what it was. The default records nothing and re-raises.
var RecordPanic = func() {
	if p := recover(); p != nil {
		panic(p)
	}
}

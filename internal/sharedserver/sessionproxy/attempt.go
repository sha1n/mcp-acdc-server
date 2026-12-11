package sessionproxy

// Attempt is one candidate launch, owned by its spawner until it is granted.
type Attempt interface {
	// Granted closes when the candidate has been granted. It never closes for
	// an attempt that retires ungranted.
	Granted() <-chan struct{}
	// Retired closes once the candidate has exited and been reaped, or never
	// started, and every descriptor of the attempt is closed. It never closes
	// when the exit cannot be proven.
	Retired() <-chan struct{}
	// Retirement is valid once Retired has closed.
	Retirement() Retirement
	// Abandon kills an ungranted candidate. It is idempotent, never waits for
	// the reap, and has issued the kill on return when a process handle
	// exists. It has no effect on a granted or retired attempt.
	Abandon()
}

// RetireReason tells why an attempt retired.
type RetireReason int

const (
	// RetiredStartFailed means the candidate never started; Err is the setup
	// or start error.
	RetiredStartFailed RetireReason = iota + 1
	// RetiredGrantExpired means the candidate did not claim its grant before
	// its grant deadline and was killed.
	RetiredGrantExpired
	// RetiredDenied means the candidate closed its end, failed the read or
	// sent a byte other than the claim before its grant deadline, and was
	// killed.
	RetiredDenied
	// RetiredAbandoned means the spawner abandoned the candidate before
	// granting it, and it was killed.
	RetiredAbandoned
	// RetiredAfterGrant means the candidate was granted and then exited on
	// its own.
	RetiredAfterGrant
)

// Retirement is the outcome of an attempt.
type Retirement struct {
	Reason RetireReason
	// Err is the start error, or the Wait error; an *exec.ExitError carries
	// the exit status.
	Err error
}

// FailedAttempt returns an attempt that is already retired with
// RetiredStartFailed and err. It is never granted.
func FailedAttempt(err error) Attempt {
	retired := make(chan struct{})
	close(retired)
	return &failedAttempt{retired: retired, err: err}
}

type failedAttempt struct {
	retired chan struct{}
	err     error
}

func (*failedAttempt) Granted() <-chan struct{} { return nil }

func (a *failedAttempt) Retired() <-chan struct{} { return a.retired }

func (a *failedAttempt) Retirement() Retirement {
	return Retirement{Reason: RetiredStartFailed, Err: a.err}
}

func (*failedAttempt) Abandon() {}

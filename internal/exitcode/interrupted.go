package exitcode

import "context"

func Interrupted(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	return New(System, CodeInterrupted,
		Say("interrupted by a signal"), "the transaction was rolled back; nothing was written")
}

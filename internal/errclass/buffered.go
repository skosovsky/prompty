package errclass

// BufferedFrameError separates a response failure from the provider recording
// error until the stream classifies each. It never reaches the public iterator.
type BufferedFrameError struct {
	Cause     error
	Recording error
}

// BufferedFailure preserves the stage even when recording alone failed.
func BufferedFailure(cause, recording error) error {
	if cause == nil && recording == nil {
		return nil
	}
	return &BufferedFrameError{Cause: cause, Recording: recording}
}

func (e *BufferedFrameError) Error() string {
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return e.Recording.Error()
}

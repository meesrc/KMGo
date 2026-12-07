//go:build !windows && !linux && !darwin

package input

const Supported = false

func NewCapturer() (Capturer, error) { return nil, ErrUnsupported }
func NewInjector() (Injector, error) { return nil, ErrUnsupported }

func NewLoginCapturer() (Capturer, error) { return nil, ErrUnsupported }
func NewLoginInjector() (Injector, error) { return nil, ErrUnsupported }

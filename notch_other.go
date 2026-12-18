//go:build !darwin

package notch

// Panel is a live notch panel. On non-darwin platforms none is ever handed out
// by [New]; the type exists so consumer code naming it still compiles.
type Panel struct{}

// Screens reports [ErrUnsupported].
func Screens() ([]Screen, error) { return nil, ErrUnsupported }

// New validates o, exactly as macOS would, and then reports [ErrUnsupported].
func New(o Options) (*Panel, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return nil, ErrUnsupported
}

// Expand reports [ErrUnsupported].
func (*Panel) Expand() error { return ErrUnsupported }

// Collapse reports [ErrUnsupported].
func (*Panel) Collapse() error { return ErrUnsupported }

// SetBody reports [ErrUnsupported] after validating c.
func (*Panel) SetBody(c Content) error {
	if err := validateContent(c); err != nil {
		return err
	}
	return ErrUnsupported
}

// SetEarsFolded reports [ErrUnsupported].
func (*Panel) SetEarsFolded(bool) error { return ErrUnsupported }

// EarsFolded reports false: there is no panel to fold.
func (*Panel) EarsFolded() bool { return false }

// SetEars reports [ErrUnsupported] after validating both ears.
func (*Panel) SetEars(left, right Content) error {
	if err := validateContent(left); err != nil {
		return err
	}
	if err := validateContent(right); err != nil {
		return err
	}
	return ErrUnsupported
}

// Info reports [ErrUnsupported].
func (*Panel) Info() (Info, error) { return Info{}, ErrUnsupported }

// Close reports [ErrUnsupported].
func (*Panel) Close() error { return ErrUnsupported }

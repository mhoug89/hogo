package stripedlocks

type options struct {
	size uint64
}

// Option configures a [StripedLocks] instance created by [New].
type Option func(*options)

// WithSize sets the number of lock stripes. If size is 0, [DefaultStripeCount] is used.
func WithSize(size uint64) Option {
	return func(o *options) {
		o.size = size
	}
}

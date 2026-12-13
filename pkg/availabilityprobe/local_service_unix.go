//go:build !windows

package availabilityprobe

import "context"

func systemServiceProbe(ctx context.Context, c Config) Result { return linuxServiceProbe(ctx, c) }

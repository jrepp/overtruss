package forward

import "context"

func LookupContext(ctx context.Context, left, right string) string { return left + right }

func Lookup(left, right string) string { return LookupContext(context.Background(), left, right) }

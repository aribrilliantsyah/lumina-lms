package common

import (
	"context"

	"lms/internal/model"
)

func sudo(ctx context.Context) context.Context { return model.Sudo(ctx) }

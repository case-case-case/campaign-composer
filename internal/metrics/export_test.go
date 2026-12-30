package metrics

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewAPIWithAge is NewAPI with another limit for the age of the numbers.
func NewAPIWithAge(pool *pgxpool.Pool, maxAge time.Duration) *API { return newAPI(pool, maxAge) }

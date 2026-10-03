# Redis

Optional. `docker compose up -d` from this folder starts Redis 7 on `localhost:6379`
(container `lumina-go-redis`, AOF persistence, volume `redis-data`).

The Go backend does not use Redis yet; Postgres (host install, database `db_lumina_go`)
is the only required service.

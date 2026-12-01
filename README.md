# RatingEnjoyer

Веб-приложение на Go и PostgreSQL для разбора матчей CS2 на FACEIT. Загружает до 50 завершённых матчей, сравнивает форму игрока по картам и показывает таблицу обеих команд с приближением HLTV Rating 2.0.

## Запуск с нуля

1. Установите Git, [Go 1.27 или новее](https://go.dev/dl/) и Docker с Compose. Запустите Docker.
2. Выполните в Bash, Zsh или Git Bash на Windows:

```sh
git clone https://github.com/Everest1k/RatingEnjoyer.git ratingenjoyer
cd ratingenjoyer
docker compose up -d --wait postgres
export DATABASE_URL='postgres://ratingenjoyer:ratingenjoyer@127.0.0.1:5432/ratingenjoyer?sslmode=disable'
export FACEIT_API_KEY='серверный ключ лежит в отчете'
go run ./cmd/ratingenjoyer
```

Приложение применит миграции при запуске. Откройте [http://127.0.0.1:8080](http://127.0.0.1:8080) и вставьте ссылку на профиль FACEIT с матчами CS2.

Чтобы остановить приложение, нажмите `Ctrl+C`. Команда `docker compose down` остановит PostgreSQL и сохранит данные в томе.

## Проверки

```sh
go test ./...
go vet ./...
```

Интеграционные тесты можно выполнить с PostgreSQL из Compose. Тесты создают отдельные временные схемы и используют тестовые ответы FACEIT.

```sh
TEST_DATABASE_URL="$DATABASE_URL" go test -count=1 -v ./...
```

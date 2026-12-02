# RatingEnjoyer

Веб-приложение на Go и PostgreSQL для разбора матчей CS2 на FACEIT. Загружает до 50 завершённых матчей, сравнивает форму игрока по картам и показывает таблицу обеих команд с приближением HLTV Rating 2.0.

## Запуск с нуля

1. Установите Git и Docker с Compose, затем запустите Docker.
2. Скачайте проект и создайте локальный файл настроек.

```sh
git clone https://github.com/Everest1k/RatingEnjoyer.git ratingenjoyer
cd ratingenjoyer
cp .env.example .env
```

3. Откройте `.env`, впишите свой серверный ключ FACEIT после `FACEIT_API_KEY=` (ключ лежит в конце отчета в приложение А) и запустите сайт и PostgreSQL.

```sh
docker compose up -d --build
```

Откройте [http://127.0.0.1:8080](http://127.0.0.1:8080) и вставьте ссылку на профиль FACEIT с матчами CS2. Приложение применяет миграции при запуске. Для просмотра журнала выполните `docker compose logs -f app`. Команда `docker compose down` остановит сайт и базу, сохранив данные в томе.

## Проверки

```sh
go test ./...
go vet ./...
```

Интеграционные тесты можно выполнить с PostgreSQL из Compose. Тесты создают отдельные временные схемы и используют тестовые ответы FACEIT.

```sh
TEST_DATABASE_URL="$DATABASE_URL" go test -count=1 -v ./...
```

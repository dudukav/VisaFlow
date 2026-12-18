# Авторизация Telegram Mini App

## Запуск

Поднимите PostgreSQL по [инструкции](postgresql.md), примените миграции и передайте API токен бота в переменной `TELEGRAM_BOT_TOKEN`. Backend проверяет подписанный `Telegram.WebApp.initData` по [документации Telegram](https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app). Данные действуют пять минут, допустимая разница часов в сторону будущего составляет 30 секунд.

```bash
docker compose up -d --wait postgres
make migrate
make run
```

`POST /api/v1/auth/telegram` принимает JSON с полем `initData`, создаёт или обновляет профиль и выдаёт сессию на 24 часа. Mini App получает её в cookie `visaflow_session` с атрибутами `HttpOnly`, `Secure` и `SameSite=Lax`. Сервер хранит хеш токена. `GET /api/v1/me` возвращает профиль активной сессии, а `DELETE /api/v1/auth/session` отзывает сессию и сбрасывает cookie.

Middleware принимает также `Authorization: Bearer <токен сессии>`. Для маршрута с `applicationId` он проверяет владельца заявки. Для чужой и отсутствующей заявки ответ одинаковый `404`. Ошибки проверки данных входа и сессии возвращают `401` без деталей.

## Локальная фикстура

Для проверки без Telegram включите фикстуру явно. Она доступна только при `APP_ENV=local` и привязке сервера к loopback-адресу. Сессии тестового пользователя принимаются только в этом режиме.

```bash
APP_ENV=local AUTH_DEV_FIXTURE=true SERVER_ADDRESS=127.0.0.1:8080 make run

curl -i http://127.0.0.1:8080/api/v1/auth/telegram \
  -H 'Content-Type: application/json' \
  -d '{"initData":"visaflow-local-fixture"}'
```

Для локального интеграционного теста передайте `VISAFLOW_TEST_DATABASE_URL`, как в [инструкции PostgreSQL](postgresql.md).

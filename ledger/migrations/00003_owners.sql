-- +goose Up
-- Записи, созданные до появления авторизации, остаются без владельца (user_id IS NULL)
-- и не видны через API. Их можно передать аккаунту запросом UPDATE ... WHERE user_id IS NULL.
ALTER TABLE budgets ADD COLUMN user_id BIGINT;
ALTER TABLE expenses ADD COLUMN user_id BIGINT;
ALTER TABLE budgets DROP CONSTRAINT budgets_category_key;
ALTER TABLE budgets ADD CONSTRAINT budgets_user_category_key UNIQUE NULLS NOT DISTINCT (user_id, category);
DROP INDEX expenses_category_date_idx;
CREATE INDEX expenses_user_category_date_idx ON expenses(user_id, category, date);

-- +goose Down
-- Откат не удаляет данные: при одинаковых категориях у разных владельцев
-- восстановление UNIQUE(category) завершится ошибкой.
DROP INDEX expenses_user_category_date_idx;
CREATE INDEX expenses_category_date_idx ON expenses(category, date);
ALTER TABLE budgets DROP CONSTRAINT budgets_user_category_key;
ALTER TABLE budgets ADD CONSTRAINT budgets_category_key UNIQUE (category);
ALTER TABLE expenses DROP COLUMN user_id;
ALTER TABLE budgets DROP COLUMN user_id;

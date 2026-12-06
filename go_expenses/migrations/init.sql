-- Таблица категорий
CREATE TABLE IF NOT EXISTS categories (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL
);

-- Пользователи и хеши паролей
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL
);

-- Расходы пользователей
CREATE TABLE IF NOT EXISTS expenses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    amount INTEGER NOT NULL,
    description TEXT NOT NULL,
    date TEXT NOT NULL,
    category_id INTEGER REFERENCES categories(id),
    user_id INTEGER REFERENCES users(id)
);

-- Добавляем начальные категории только в пустую таблицу
INSERT INTO categories (name)
SELECT name
FROM (
    SELECT 'Еда' AS name
    UNION ALL SELECT 'Транспорт'
    UNION ALL SELECT 'Развлечения'
    UNION ALL SELECT 'ЖКХ'
)
WHERE NOT EXISTS (SELECT 1 FROM categories);
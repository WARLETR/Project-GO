package main

import (
	"database/sql"
	"errors"
	"os"
)

var errCategory = errors.New("выберите существующую категорию")

// Структура пользователя для базы
type User struct {
	Id           int
	Email        string
	PasswordHash string
}

// Структура одной траты с учетом категории
type Expense struct {
	Id           int
	UserId       int
	Amount       int
	Description  string
	Date         string
	CategoryId   int
	CategoryName string
}

// Структура категории расходов
type Category struct {
	Id   int
	Name string
}

// Структуры для вывода статистики
type CatStat struct {
	Category string `json:"category"`
	Total    int    `json:"total"`
}

type MonthStat struct {
	Month string `json:"month"`
	Total int    `json:"total"`
}

// Репозиторий для изоляции всех SQL-запросов к базе данных
type ExpenseRepository struct {
	db *sql.DB
}

// Создаём таблицы и обновляем базу от старых версий проекта
func (repo *ExpenseRepository) Init() error {
	schema, err := os.ReadFile("migrations/init.sql")
	if err != nil {
		return err
	}

	tx, err := repo.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(string(schema)); err != nil {
		return err
	}

	rows, err := tx.Query("SELECT name FROM pragma_table_info('expenses')")
	if err != nil {
		return err
	}

	columns := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	if !columns["category_id"] {
		if _, err := tx.Exec("ALTER TABLE expenses ADD COLUMN category_id INTEGER REFERENCES categories(id)"); err != nil {
			return err
		}
	}
	if !columns["user_id"] {
		if _, err := tx.Exec("ALTER TABLE expenses ADD COLUMN user_id INTEGER REFERENCES users(id)"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Добавление нового пользователя при регистрации
func (repo *ExpenseRepository) CreateUser(email string, passwordHash string) error {
	result, err := repo.db.Exec(`
		INSERT INTO users (email, password_hash) VALUES (?, ?)
		ON CONFLICT(email) DO NOTHING
	`, email, passwordHash)
	if err != nil {
		return err
	}
	return checkResult(result)
}

// Поиск пользователя по почте для проверки пароля при логине
func (repo *ExpenseRepository) GetUserByEmail(email string) (User, error) {
	var u User
	err := repo.db.QueryRow(
		"SELECT id, email, password_hash FROM users WHERE email = ?", email,
	).Scan(&u.Id, &u.Email, &u.PasswordHash)
	return u, err
}

// Достаем список всех категорий для выпадающего списка в форме
func (repo *ExpenseRepository) GetCategories() ([]Category, error) {
	rows, err := repo.db.Query("SELECT id, name FROM categories ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cats []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Id, &c.Name); err != nil {
			return nil, err
		}
		cats = append(cats, c)
	}
	return cats, rows.Err()
}

// Проверяем категорию и для старых баз, где нет внешнего ключа
func (repo *ExpenseRepository) checkCategory(id int) error {
	var exists bool
	err := repo.db.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)", id,
	).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return errCategory
	}
	return nil
}

// Добавление новой траты в базу через защищенные плейсхолдеры
func (repo *ExpenseRepository) Create(e Expense) error {
	if err := repo.checkCategory(e.CategoryId); err != nil {
		return err
	}
	_, err := repo.db.Exec(`
		INSERT INTO expenses (amount, description, date, category_id, user_id)
		VALUES (?, ?, ?, ?, ?)
	`, e.Amount, e.Description, e.Date, e.CategoryId, e.UserId)
	return err
}

// Получение трат с фильтрацией по категории и датам через LEFT JOIN
func (repo *ExpenseRepository) GetAllFiltered(userId int, catID, dateFrom, dateTo string) ([]Expense, error) {
	query := `
		SELECT e.id, e.amount, e.description, e.date, COALESCE(c.name, 'Без категории')
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.user_id = ?
	`
	args := []any{userId}

	if catID != "" && catID != "0" {
		query += " AND e.category_id = ?"
		args = append(args, catID)
	}
	if dateFrom != "" {
		query += " AND e.date >= ?"
		args = append(args, dateFrom)
	}
	if dateTo != "" {
		query += " AND e.date <= ?"
		args = append(args, dateTo)
	}
	query += " ORDER BY e.date DESC, e.id DESC"

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var expenses []Expense
	for rows.Next() {
		var e Expense
		if err := rows.Scan(&e.Id, &e.Amount, &e.Description, &e.Date, &e.CategoryName); err != nil {
			return nil, err
		}
		expenses = append(expenses, e)
	}
	return expenses, rows.Err()
}

// Поиск конкретной траты по ее id для страницы редактирования
func (repo *ExpenseRepository) GetByID(id, userId int) (Expense, error) {
	var e Expense
	err := repo.db.QueryRow(`
		SELECT id, amount, description, date, COALESCE(category_id, 0)
		FROM expenses WHERE id = ? AND user_id = ?
	`, id, userId).Scan(&e.Id, &e.Amount, &e.Description, &e.Date, &e.CategoryId)
	return e, err
}

// Изменение данных существующей траты в базе по id
func (repo *ExpenseRepository) Update(e Expense) error {
	if err := repo.checkCategory(e.CategoryId); err != nil {
		return err
	}
	result, err := repo.db.Exec(`
		UPDATE expenses SET amount = ?, description = ?, date = ?, category_id = ?
		WHERE id = ? AND user_id = ?
	`, e.Amount, e.Description, e.Date, e.CategoryId, e.Id, e.UserId)
	if err != nil {
		return err
	}
	return checkResult(result)
}

// Удаляем расход только у его владельца
func (repo *ExpenseRepository) Delete(id, userId int) error {
	result, err := repo.db.Exec(
		"DELETE FROM expenses WHERE id = ? AND user_id = ?", id, userId,
	)
	if err != nil {
		return err
	}
	return checkResult(result)
}

func checkResult(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Считаем общую сумму трат по каждой категории за выбранный период
func (repo *ExpenseRepository) GetStatsByCategory(userId int, dateFrom, dateTo string) ([]CatStat, error) {
	query := `
		SELECT COALESCE(c.name, 'Без категории'), SUM(e.amount)
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.user_id = ?
	`
	args := []any{userId}
	if dateFrom != "" {
		query += " AND e.date >= ?"
		args = append(args, dateFrom)
	}
	if dateTo != "" {
		query += " AND e.date <= ?"
		args = append(args, dateTo)
	}
	query += " GROUP BY c.name ORDER BY c.name"

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	stats := make([]CatStat, 0)
	for rows.Next() {
		var s CatStat
		if err := rows.Scan(&s.Category, &s.Total); err != nil {
			return nil, err
		}
		stats = append(stats, s)
	}
	return stats, rows.Err()
}

// Считаем сумму трат по месяцам за конкретный год
func (repo *ExpenseRepository) GetStatsByMonth(userId int, year string) ([]MonthStat, error) {
	query := `
		SELECT substr(date, 1, 7) AS month, SUM(amount)
		FROM expenses WHERE user_id = ?
	`
	args := []any{userId}
	if year != "" {
		query += " AND substr(date, 1, 4) = ?"
		args = append(args, year)
	}
	query += " GROUP BY month ORDER BY month"

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	stats := make([]MonthStat, 0)
	for rows.Next() {
		var s MonthStat
		if err := rows.Scan(&s.Month, &s.Total); err != nil {
			return nil, err
		}
		stats = append(stats, s)
	}
	return stats, rows.Err()
}

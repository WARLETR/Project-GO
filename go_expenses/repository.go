package main

import "database/sql"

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

// Добавление нового пользователя при регистрации
func (repo *ExpenseRepository) CreateUser(email string, passwordHash string) error {
	_, err := repo.db.Exec("INSERT INTO users (email, password_hash) VALUES (?, ?)", email, passwordHash)
	return err
}

// Поиск пользователя по почте для проверки пароля при логине
func (repo *ExpenseRepository) GetUserByEmail(email string) (User, error) {
	var u User
	row := repo.db.QueryRow("SELECT id, email, password_hash FROM users WHERE email = ?", email)
	err := row.Scan(&u.Id, &u.Email, &u.PasswordHash)
	return u, err
}

// Достаем список всех категорий для выпадающего списка в форме
func (repo *ExpenseRepository) GetCategories() []Category {
	rows, err := repo.db.Query("SELECT id, name FROM categories")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var cats []Category
	for rows.Next() {
		var c Category
		rows.Scan(&c.Id, &c.Name)
		cats = append(cats, c)
	}
	return cats
}

// Добавление новой траты в базу через защищенные плейсхолдеры
func (repo *ExpenseRepository) Create(e Expense) {
	repo.db.Exec("INSERT INTO expenses (amount, description, date, category_id, user_id) VALUES (?, ?, ?, ?, ?)",
		e.Amount, e.Description, e.Date, e.CategoryId, e.UserId)
}

// Получение трат с фильтрацией по категории и датам через LEFT JOIN
func (repo *ExpenseRepository) GetAllFiltered(userId int, catID string, dateFrom string, dateTo string) []Expense {
	query := `
		SELECT e.id, e.amount, e.description, e.date, COALESCE(c.name, 'Без категории') 
		FROM expenses e 
		LEFT JOIN categories c ON e.category_id = c.id 
		WHERE e.user_id = ?
	`
	var args []interface{}
	args = append(args, userId)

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

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var mas []Expense
	for rows.Next() {
		var e Expense
		rows.Scan(&e.Id, &e.Amount, &e.Description, &e.Date, &e.CategoryName)
		mas = append(mas, e)
	}
	return mas
}

// Поиск конкретной траты по ее id для страницы редактирования
func (repo *ExpenseRepository) GetByID(id int, userId int) Expense {
	var e Expense
	rows, err := repo.db.Query("SELECT id, amount, description, date, category_id FROM expenses WHERE id = ? AND user_id = ?", id, userId)
	if err != nil {
		return e
	}
	defer rows.Close()

	for rows.Next() {
		rows.Scan(&e.Id, &e.Amount, &e.Description, &e.Date, &e.CategoryId)
	}
	return e
}

// Изменение данных существующей траты в базе по id
func (repo *ExpenseRepository) Update(e Expense) {
	repo.db.Exec("UPDATE expenses SET amount = ?, description = ?, date = ?, category_id = ? WHERE id = ? AND user_id = ?",
		e.Amount, e.Description, e.Date, e.CategoryId, e.Id, e.UserId)
}

// Полное удаление записи из базы по ее id
func (repo *ExpenseRepository) Delete(id int, userId int) {
	repo.db.Exec("DELETE FROM expenses WHERE id = ?", id)
}

// Считаем общую сумму трат по каждой категории за выбранный период
func (repo *ExpenseRepository) GetStatsByCategory(userId int, dateFrom string, dateTo string) []CatStat {
	query := `
		SELECT COALESCE(c.name, 'Без категории'), SUM(e.amount)
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.user_id = ?
	`
	var args []interface{}
	args = append(args, userId)

	if dateFrom != "" {
		query += " AND e.date >= ?"
		args = append(args, dateFrom)
	}
	if dateTo != "" {
		query += " AND e.date <= ?"
		args = append(args, dateTo)
	}

	query += " GROUP BY c.name"

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var mas []CatStat
	for rows.Next() {
		var s CatStat
		rows.Scan(&s.Category, &s.Total)
		mas = append(mas, s)
	}
	return mas
}

// Считаем сумму трат по месяцам за конкретный год
func (repo *ExpenseRepository) GetStatsByMonth(userId int, year string) []MonthStat {
	query := `
		SELECT substr(date, 1, 7) as m, SUM(amount)
		FROM expenses
		WHERE user_id = ?
	`
	var args []interface{}
	args = append(args, userId)

	if year != "" {
		query += " AND substr(date, 1, 4) = ?"
		args = append(args, year)
	}

	query += " GROUP BY m ORDER BY m"

	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var mas []MonthStat
	for rows.Next() {
		var s MonthStat
		rows.Scan(&s.Month, &s.Total)
		mas = append(mas, s)
	}
	return mas
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var repo ExpenseRepository

// Хранилище сессий в оперативной памяти: токен -> user_id
var sessions = make(map[string]int)

type contextKey string

const userKey contextKey = "userID"

// Мидлварь для проверки авторизации
func AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session_token")
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		userId, ok := sessions[cookie.Value]
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		ctx := context.WithValue(r.Context(), userKey, userId)
		next(w, r.WithContext(ctx))
	}
}

// Страница регистрации
func RegisterPage(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tmpl, err := template.ParseFiles("templates/layout.html", "templates/register.html")
		if err != nil {
			http.Error(w, "Ошибка шаблона", 500)
			return
		}
		tmpl.ExecuteTemplate(w, "layout", nil)
		return
	}

	if r.Method == http.MethodPost {
		r.ParseForm()
		email := r.FormValue("email")
		password := r.FormValue("password")

		if email == "" || password == "" {
			http.Error(w, "Заполните все поля", http.StatusBadRequest)
			return
		}

		// Хешируем пароль
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			http.Error(w, "Ошибка хеширования", 500)
			return
		}

		err = repo.CreateUser(email, string(hashedPassword))
		if err != nil {
			http.Error(w, "Пользователь с таким email уже существует", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

// Страница входа
func LoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tmpl, err := template.ParseFiles("templates/layout.html", "templates/login.html")
		if err != nil {
			http.Error(w, "Ошибка шаблона", 500)
			return
		}
		tmpl.ExecuteTemplate(w, "layout", nil)
		return
	}

	if r.Method == http.MethodPost {
		r.ParseForm()
		email := r.FormValue("email")
		password := r.FormValue("password")

		user, err := repo.GetUserByEmail(email)
		if err != nil {
			http.Error(w, "Неверный логин или пароль", http.StatusUnauthorized)
			return
		}

		err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
		if err != nil {
			http.Error(w, "Неверный логин или пароль", http.StatusUnauthorized)
			return
		}

		// Генерируем токен и сохраняем сессию
		token := uuid.New().String()
		sessions[token] = user.Id

		http.SetCookie(w, &http.Cookie{
			Name:     "session_token",
			Value:    token,
			Expires:  time.Now().Add(24 * time.Hour),
			HttpOnly: true,
		})

		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// Страница выхода
func LogoutPage(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("session_token")
	if err == nil {
		delete(sessions, cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session_token",
		Value:    "",
		Expires:  time.Now().Add(-1 * time.Hour),
		HttpOnly: true,
	})

	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Главная страница: обработка формы POST и вывод списка с фильтрами GET
func MainPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	userId := r.Context().Value(userKey).(int)

	// Обработка отправки формы добавления траты
	if r.Method == http.MethodPost {
		r.ParseForm()
		amount, _ := strconv.Atoi(r.FormValue("amount"))
		description := r.FormValue("description")
		date := r.FormValue("date")
		catID, _ := strconv.Atoi(r.FormValue("category_id"))

		newExpense := Expense{
			UserId:      userId,
			Amount:      amount,
			Description: description,
			Date:        date,
			CategoryId:  catID,
		}

		repo.Create(newExpense)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	// Считываем параметры фильтрации из адресной строки
	catFilter := r.URL.Query().Get("category")
	fromFilter := r.URL.Query().Get("date_from")
	toFilter := r.URL.Query().Get("date_to")

	expensesList := repo.GetAllFiltered(userId, catFilter, fromFilter, toFilter)
	categoriesList := repo.GetCategories()

	data := struct {
		Expenses    []Expense
		Categories  []Category
		SelectedCat string
		DateFrom    string
		DateTo      string
	}{
		Expenses:    expensesList,
		Categories:  categoriesList,
		SelectedCat: catFilter,
		DateFrom:    fromFilter,
		DateTo:      toFilter,
	}

	// Генерация интерфейса главной страницы через шаблонизатор
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/index.html")
	if err != nil {
		http.Error(w, "Ошибка шаблона", 500)
		return
	}

	tmpl.ExecuteTemplate(w, "layout", data)
}

// Страница удаления записи по id
func DeletePage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	id_str := r.URL.Query().Get("id")
	id, _ := strconv.Atoi(id_str)
	repo.Delete(id, userId)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Страница редактирования траты (GET - показать форму со старыми данными, POST - сохранить)
func EditPage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)

	if r.Method == "POST" {
		r.ParseForm()
		id, _ := strconv.Atoi(r.FormValue("id"))
		amount, _ := strconv.Atoi(r.FormValue("amount"))
		description := r.FormValue("description")
		date := r.FormValue("date")
		catID, _ := strconv.Atoi(r.FormValue("category_id"))

		exp := Expense{
			Id:          id,
			UserId:      userId,
			Amount:      amount,
			Description: description,
			Date:        date,
			CategoryId:  catID,
		}

		repo.Update(exp)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	id_str := r.URL.Query().Get("id")
	id, _ := strconv.Atoi(id_str)
	exp := repo.GetByID(id, userId)
	categoriesList := repo.GetCategories()

	data := struct {
		Exp        Expense
		Categories []Category
	}{
		Exp:        exp,
		Categories: categoriesList,
	}

	tmpl, err := template.ParseFiles("templates/layout.html", "templates/edit.html")
	if err != nil {
		http.Error(w, "Ошибка шаблона", 500)
		return
	}

	tmpl.ExecuteTemplate(w, "layout", data)
}

// Страница со статистикой (6 этап)
func StatsPage(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/stats.html")
	if err != nil {
		http.Error(w, "Ошибка шаблона", 500)
		return
	}
	tmpl.ExecuteTemplate(w, "layout", nil)
}

// API для кругового графика по категориям (6 этап)
func StatsByCategoryAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	dateFrom := r.URL.Query().Get("date_from")
	dateTo := r.URL.Query().Get("date_to")

	stats := repo.GetStatsByCategory(userId, dateFrom, dateTo)
	if stats == nil {
		stats = []CatStat{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// API для столбчатого графика по месяцам (6 этап)
func StatsByMonthAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	year := r.URL.Query().Get("year")

	stats := repo.GetStatsByMonth(userId, year)
	if stats == nil {
		stats = []MonthStat{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// Страница "О проекте"
func AboutPage(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/about.html")
	if err != nil {
		http.Error(w, "Ошибка", 500)
		return
	}
	tmpl.ExecuteTemplate(w, "layout", nil)
}

// Страница Ping-Pong проверки
func PingPage(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("pong"))
}

func main() {
	// Подключение к базе данных SQLite
	db, err := sql.Open("sqlite", "expenses.db")
	if err != nil {
		log.Fatal(err)
	}

	// Автоматическое создание таблиц, если их нет
	db.Exec("CREATE TABLE IF NOT EXISTS categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)")
	db.Exec("CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, email TEXT UNIQUE, password_hash TEXT)")
	db.Exec("CREATE TABLE IF NOT EXISTS expenses (id INTEGER PRIMARY KEY AUTOINCREMENT, amount INTEGER, description TEXT, date TEXT, category_id INTEGER, user_id INTEGER)")

	// Заполнение дефолтных категорий, если таблица пустая
	var count int
	db.QueryRow("SELECT COUNT(*) FROM categories").Scan(&count)
	if count == 0 {
		db.Exec("INSERT INTO categories (name) VALUES ('Еда')")
		db.Exec("INSERT INTO categories (name) VALUES ('Транспорт')")
		db.Exec("INSERT INTO categories (name) VALUES ('Развлечения')")
		db.Exec("INSERT INTO categories (name) VALUES ('ЖКХ')")
	}

	repo = ExpenseRepository{db: db}

	// Создание и настройка маршрутизатора
	mux := http.NewServeMux()
	mux.HandleFunc("/register", RegisterPage)
	mux.HandleFunc("/login", LoginPage)
	mux.HandleFunc("/logout", LogoutPage)
	mux.HandleFunc("/", AuthMiddleware(MainPage))
	mux.HandleFunc("/delete", AuthMiddleware(DeletePage))
	mux.HandleFunc("/edit", AuthMiddleware(EditPage))
	mux.HandleFunc("/stats", AuthMiddleware(StatsPage))
	mux.HandleFunc("/api/stats/by-category", AuthMiddleware(StatsByCategoryAPI))
	mux.HandleFunc("/api/stats/by-month", AuthMiddleware(StatsByMonthAPI))
	mux.HandleFunc("GET /about", AboutPage)
	mux.HandleFunc("GET /ping", PingPage)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	log.Println("Сервер запущен на http://localhost:8080")
	http.ListenAndServe(":8080", mux)
}

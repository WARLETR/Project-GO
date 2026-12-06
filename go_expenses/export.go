package main

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
)

// Описание и название категории должны открываться в таблице как текст
func csvText(value string) string {
	text := strings.TrimSpace(value)
	if text != "" && strings.ContainsRune("=+-@", rune(text[0])) {
		return "'" + value
	}
	return value
}

// Скачиваем расходы текущего пользователя
func ExportPage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	expenses, err := repo.GetAllFiltered(userId, "", "", "")
	if err != nil {
		serverError(w, err)
		return
	}

	var file bytes.Buffer
	file.WriteString("\uFEFF") // Чтобы Excel распознал UTF-8
	writer := csv.NewWriter(&file)
	writer.Comma = ';'
	writer.UseCRLF = true

	records := [][]string{{"Дата", "Категория", "Сумма", "Описание"}}
	for _, e := range expenses {
		records = append(records, []string{
			e.Date, csvText(e.CategoryName), strconv.Itoa(e.Amount), csvText(e.Description),
		})
	}
	if err := writer.WriteAll(records); err != nil {
		serverError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="expenses.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(file.Bytes())
}

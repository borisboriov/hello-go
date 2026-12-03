package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/borisboriov/hello-go/ledger"
)

func main() {
	ctx := context.Background()
	service, closeFn, err := ledger.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer closeFn()
	fmt.Println("Ledger service started")
	// Демо пишет данные одного владельца: DEMO_USER_ID, по умолчанию 1.
	owner := int64(1)
	if value := os.Getenv("DEMO_USER_ID"); value != "" {
		owner, err = strconv.ParseInt(value, 10, 64)
		if err != nil || owner <= 0 {
			log.Fatal("DEMO_USER_ID must be a positive integer")
		}
	}
	// Разные структуры проверяются через один интерфейс (полиморфизм).
	validationExamples := []ledger.Validatable{
		ledger.Transaction{Amount: 6500, Category: "Транспорт", Date: "2026-10-21"},
		ledger.Budget{Category: "Транспорт", Limit: 150000},
		ledger.Transaction{Amount: -100, Category: "Книги"},
		ledger.Budget{Category: "Книги", Limit: 0},
	}
	for _, v := range validationExamples {
		if err := ledger.CheckValid(v); err != nil {
			fmt.Printf("Проверка %T: %v\n", v, err)
			continue
		}
		fmt.Printf("Проверка %T: данные корректны\n", v)
	}

	file, err := os.Open("budgets.json")
	if err != nil {
		log.Fatalf("Не удалось открыть budgets.json: %v", err)
	}
	defer file.Close()
	if err := service.LoadBudgets(ctx, owner, bufio.NewReader(file)); err != nil {
		log.Fatal(err)
	}

	if err := service.SetBudget(ctx, owner, ledger.Budget{Category: "Транспорт", Limit: 150000}); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Бюджеты загружены. Лимит на транспорт обновлён до 150000 коп.")

	examples := []ledger.Transaction{
		{Amount: 200000, Category: "Продукты", Description: "Покупка продуктов", Date: "2026-10-05"},
		{Amount: 300000, Category: "Продукты", Description: "Покупка в пределах остатка", Date: "2026-10-05"},
		{Amount: 10000, Category: "Продукты", Description: "Покупка сверх бюджета", Date: "2026-10-05"},
		{Amount: 6500, Category: "Транспорт", Description: "Поездка на метро", Date: "2026-10-05"},
		{Amount: 35000, Category: "Книги", Description: "Учебник Go", Date: "2026-10-05"},
		{Amount: 0, Category: "Книги", Description: "Нулевая сумма", Date: "2026-10-05"},
	}
	for _, tx := range examples {
		if err := service.AddTransaction(ctx, owner, tx); err != nil {
			fmt.Printf("Отказ: %s — %v\n", tx.Description, err)
			continue
		}
		fmt.Printf("Добавлено: %s\n", tx.Description)
	}
	fmt.Println("Сохранённые транзакции:")
	transactions, err := service.ListTransactions(ctx, owner)
	if err != nil {
		log.Fatal(err)
	}
	for _, tx := range transactions {
		fmt.Printf("ID: %d | Сумма: %d коп. | Категория: %s | Описание: %s | Дата: %s\n", tx.ID, tx.Amount, tx.Category, tx.Description, tx.Date)
	}

	// Повторные вызовы показывают кеш Redis: первый даёт cache miss, второй — cache hit.
	fmt.Println("Кеш Redis: каждый запрос выполняется дважды (см. cache miss/hit в логах)")
	for i := 1; i <= 2; i++ {
		start := time.Now()
		budgets, err := service.ListBudgets(ctx, owner)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("ListBudgets #%d: бюджетов %d, за %s\n", i, len(budgets), time.Since(start))
	}
	for i := 1; i <= 2; i++ {
		start := time.Now()
		report, err := service.GetReportSummary(ctx, owner, "2026-10-01", "2026-10-31")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("GetReportSummary #%d: итого %d коп., категорий %d, за %s\n", i, report.Total, len(report.Categories), time.Since(start))
	}
}

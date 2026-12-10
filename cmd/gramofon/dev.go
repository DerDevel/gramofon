//go:build gramofon_dev

package main

// Сборка с тегом gramofon_dev подключает локальный протокол автоматизации GOUI
// (gui/dev): при заданном GOUI_DEV_ADDR приложение принимает команды ввода
// и отдаёт снимок дерева виджетов. В обычную сборку сервер не попадает.
// Отладочная сборка не устанавливает launcher — иначе проверки переписали бы
// его путём до временного бинарника.
import _ "github.com/golang-gui/goui/gui/dev"

const devMode = true

//go:build windows

package traybridge

import (
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// stopWait — верхняя граница ожидания акцептора при Stop: завершение
// приложения не должно висеть на pipe-сервере.
var stopWait = 3 * time.Second

// Server — pipe-сервер «одна строка — один ответ». Один roundtrip на
// соединение: клиент пишет строку с '\n', читает ответ, закрывает.
type Server struct {
	name    string
	handler func(line []byte) []byte
	logf    func(level, msg string)

	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

// NewServer — сервер не стартует до Run; logf может быть nil.
func NewServer(name string, handler func(line []byte) []byte, logf func(level, msg string)) *Server {
	return &Server{name: name, handler: handler, logf: logf, stop: make(chan struct{}), done: make(chan struct{})}
}

func (s *Server) warn(msg string) {
	if s.logf != nil {
		s.logf("warn", "traybridge: "+msg)
	}
}

// Run — акцептор; блокирует горутину до Stop. Канал остановки никогда не
// обнуляется: waitClient получает его значением, nil-канал сделал бы цикл
// неостанавливаемым (select по nil всегда уходит в default).
//
// Инвариант: в любой момент существует хотя бы один слушающий экземпляр.
// Следующий создаётся ДО передачи подключившегося в обслуживание — иначе
// при быстром обработчике экземпляр закрывается раньше, чем создан запасной,
// на миг не остаётся ни одного, и параллельный клиент получает
// ERROR_FILE_NOT_FOUND, то есть ложный офлайн.
func (s *Server) Run() {
	defer close(s.done)
	h, ok := s.listen()
	if !ok {
		return
	}
	for {
		connected, _ := waitClient(s.stop, h)
		if !connected {
			_ = windows.CloseHandle(h)
			select {
			case <-s.stop:
				return
			default:
			}
			h, ok = s.listen()
			if !ok {
				return
			}
			continue
		}
		next, ok := s.listen()
		if !ok {
			_ = windows.CloseHandle(h)
			return
		}
		go s.serveConn(h)
		h = next
	}
}

// listen — слушающий экземпляр трубы; неудача повторяется раз в секунду
// до успеха или Stop.
func (s *Server) listen() (windows.Handle, bool) {
	for {
		h, err := createPipeInstance(s.name)
		if err == nil {
			return h, true
		}
		s.warn("create pipe: " + err.Error())
		select {
		case <-s.stop:
			return 0, false
		case <-time.After(time.Second):
		}
	}
}

// Stop — завершить акцептор (соединения в обслуживании дообслуживаются).
// Повторный вызов и вызов до Run безопасны; ожидание ограничено stopWait.
func (s *Server) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	select {
	case <-s.done:
	case <-time.After(stopWait):
	}
}

func (s *Server) serveConn(h windows.Handle) {
	// Порядок обязателен: сначала разрыв, затем закрытие. Отложенные вызовы
	// идут в обратном порядке — закрытый номер хендла другая горутина занимает
	// мгновенно, и разрыв доставался бы её трубе (ловилось нагрузочным тестом).
	defer windows.CloseHandle(h)
	defer windows.DisconnectNamedPipe(h)
	line, err := readLineTO(h, time.Now().Add(pipeCmdTimeout))
	if err != nil || len(line) == 0 {
		return
	}
	resp := s.handler(line)
	resp = append(resp, '\n')
	// Обработчик мог работать долго (переустановка службы): на запись —
	// отдельный срок; исчезнувший клиент обрывает трубу сразу.
	if err := writeAllTO(h, resp, time.Now().Add(pipeRespTimeout)); err != nil {
		return
	}
	// DisconnectNamedPipe выбрасывает непрочитанное: клиент, не успевший
	// прочитать ответ, получает «No process is on the other end of the pipe».
	flushPipe(h, time.Now().Add(pipeRespTimeout))
}

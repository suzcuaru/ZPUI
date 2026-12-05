//go:build windows

package dnsproxy

// Минимальный разбор DNS-проводки (RFC 1035) без сторонних библиотек:
// прокси пересылает запросы как есть, поэтому полного парсера не нужно —
// только вопрос (ключ кэша), TTL ответов (время жизни кэша) и служебные
// биты (TC, RCODE).

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
)

// errBadMsg — сообщение не разобрать как DNS (короткое/битое).
var errBadMsg = errors.New("malformed dns message")

// skipName пропускает доменное имя в сообщении (с поддержкой compression
// pointers 0xC0xx — встречаются в ответах); возвращает смещение после имени.
func skipName(msg []byte, off int) int {
	for {
		if off >= len(msg) {
			return -1
		}
		b := msg[off]
		switch b & 0xC0 {
		case 0x00: // обычный лейбл: длина + байты
			if b == 0 {
				return off + 1
			}
			off += 1 + int(b)
		case 0xC0: // указатель: 2 байта, дальше имя не продолжается
			if off+2 > len(msg) {
				return -1
			}
			return off + 2
		default: // 0x40/0x80 — зарезервированные префиксы, валидатор их бракует
			return -1
		}
	}
}

// questionEnd — смещение конца секции QUESTION (в вопросе имена не сжимаются).
func questionEnd(msg []byte) (int, error) {
	if len(msg) < 12 {
		return 0, errBadMsg
	}
	qd := int(binary.BigEndian.Uint16(msg[4:6]))
	if qd == 0 {
		return 0, errBadMsg
	}
	off := 12
	for i := 0; i < qd; i++ {
		off = skipName(msg, off)
		if off < 0 || off+4 > len(msg) {
			return 0, errBadMsg
		}
		off += 4 // QTYPE + QCLASS
	}
	return off, nil
}

// validQuery — пакет похож на запрос: есть заголовок и хотя бы один вопрос.
func validQuery(q []byte) bool {
	_, err := questionEnd(q)
	return err == nil
}

// isQuery — флаг QR сброшен (пакет — запрос, не ответ).
func isQuery(q []byte) bool {
	return len(q) >= 12 && q[2]&0x80 == 0
}

// isTC — в ответе установлен бит усечения (нужен повтор по TCP).
func isTC(resp []byte) bool {
	return len(resp) >= 12 && resp[2]&0x02 != 0
}

// rcode — код ответа (0 NOERROR, 3 NXDOMAIN, 2 SERVFAIL, …).
func rcode(resp []byte) int {
	if len(resp) < 12 {
		return -1
	}
	return int(resp[3] & 0x0F)
}

// cacheKey — ключ кэша: хэш запроса с обнулённым ID (ID клиента в ключ не
// входит — ответы переиспользуются для любого запросившего).
func cacheKey(q []byte) string {
	norm := append([]byte(nil), q...)
	if len(norm) >= 2 {
		norm[0], norm[1] = 0, 0
	}
	sum := sha256.Sum256(norm)
	return hex.EncodeToString(sum[:16])
}

// responseMinTTL — минимальный TTL среди секций ANSWER и AUTHORITY
// (authority несёт SOA для негативных ответов NXDOMAIN/NODATA).
// 0 — разобрать не удалось (упрощённая защита: короткий дефолт).
func responseMinTTL(resp []byte) uint32 {
	if len(resp) < 12 {
		return 0
	}
	an := int(binary.BigEndian.Uint16(resp[6:8]))
	ns := int(binary.BigEndian.Uint16(resp[8:10]))
	off, err := questionEnd(resp)
	if err != nil {
		return 0
	}
	min := uint32(0)
	for i := 0; i < an+ns; i++ {
		off = skipName(resp, off)
		if off < 0 || off+10 > len(resp) {
			break
		}
		ttl := binary.BigEndian.Uint32(resp[off+4 : off+8])
		rdlen := int(binary.BigEndian.Uint16(resp[off+8 : off+10]))
		off += 10 + rdlen
		if off > len(resp) {
			break
		}
		if i == 0 || ttl < min {
			min = ttl
		}
	}
	return min
}

// queryName — имя из первой записи QUESTION (нижний регистр); "" — не разобрать.
// Антиподмена: суффикс-фильтр подменяемых доменов работает по имени запроса.
func queryName(q []byte) string {
	end, err := questionEnd(q)
	if err != nil || end <= 13 {
		return ""
	}
	var sb strings.Builder
	off := 12
	for off < end-4 {
		l := int(q[off])
		if l == 0 || off+1+l > end-4 {
			break
		}
		if sb.Len() > 0 {
			sb.WriteByte('.')
		}
		sb.Write(q[off+1 : off+1+l])
		off += 1 + l
	}
	return strings.ToLower(sb.String())
}

// rewriteID — копия сообщения с подменённым ID (отдача из кэша / ответ клиенту).
func rewriteID(msg []byte, id uint16) []byte {
	out := append([]byte(nil), msg...)
	if len(out) >= 2 {
		binary.BigEndian.PutUint16(out[0:2], id)
	}
	return out
}

// servfailReply — синтез SERVFAIL для запроса: все апстримы не ответили.
// Клиент (системный резолвер) получает явный отказ вместо молчания и таймаутов.
func servfailReply(q []byte) []byte {
	end, err := questionEnd(q)
	if err != nil {
		return nil
	}
	resp := make([]byte, 12, end)
	copy(resp, q[:12])                             // ID и RD от запроса
	resp[2] = 0x80 | (q[2] & 0x78) | (q[2] & 0x01) // QR=1, opcode и RD сохранены
	resp[3] = 0x80 | 0x02                          // RA=1, RCODE=2 (SERVFAIL)
	binary.BigEndian.PutUint16(resp[6:8], 0)       // ANCOUNT
	binary.BigEndian.PutUint16(resp[8:10], 0)      // NSCOUNT
	binary.BigEndian.PutUint16(resp[10:12], 0)     // ARCOUNT
	resp = append(resp, q[12:end]...)              // секция QUESTION как есть (без EDNS)
	return resp
}

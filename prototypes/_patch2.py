import io, re

p = 'repro-tray.html'
t = io.open(p, encoding='utf-8').read()

# 1) убрать бейдж обновления из шапки (индикатор — строка «Доступно обновление…»)
t, n = re.subn(r'<span class="upd-badge" id="hUpd"[^>]*>[^<]*</span>', '', t, count=1)
assert n == 1, 'badge not found'

# 2) убрать строку «Тема» из НАСТРОЕК (тема управляется в приложении)
start = t.find('<div class="stg-row" data-stg="theme">')
assert start > 0
end = t.find('</div>', start) + len('</div>')
seg = t[start:end]
assert 'Тема' in seg and 'stg-sel' in seg
t = t[:start] + t[end:]

# 3) null-safe запись версии запрета
old = "    $('zbVer').textContent = (s.engine && s.engine.version) ? s.engine.version : '';"
new = "    var zv = $('zbVer'); if (zv) zv.textContent = (s.engine && s.engine.version) ? s.engine.version : '';"
assert t.count(old) == 1
t = t.replace(old, new, 1)

io.open(p, 'w', encoding='utf-8', newline='\n').write(t)
print('badge gone:', 'upd-badge' not in t, '| theme row gone:', 'data-stg="theme"' not in t)

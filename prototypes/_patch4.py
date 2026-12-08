import io, re

p = 'repro-tray.html'
t = io.open(p, encoding='utf-8').read()

# 1) снести оставшийся блок ОБНОВЛЕНИЯ (cap + кнопки) из Управления
start = t.find('<div id="updWrap" class="hidden">')
if start < 0:
    # возможно стал видимым/без hidden
    start = t.find('<div id="updWrap"')
assert start > 0, 'updWrap not found'
# конец: закрытие div updWrap — найдём балансом
depth = 0
i = start
while True:
    o = t.find('<div', i)
    c = t.find('</div>', i)
    if o != -1 and o < c:
        depth += 1
        i = o + 4
    else:
        depth -= 1
        i = c + 6
        if depth == 0:
            end = i
            break
t = t[:start] + t[end:]
print('updWrap removed')

# 2) убрать заголовок «НАСТРОЙКИ» (stgZap)
t = t.replace('<div class="stg-grp" id="stgZap">Настройки</div>\n', '', 1)
print('НАСТРОЙКИ cap removed')

# 3) навигацию (Стратегия/Запрет/Управление) перенести в шапку справа — компактные иконки-кнопки
nav_rows = []
for act in ('strategy', 'zapretTab', 'manageTab'):
    s = t.find('<button class="row" data-act="%s"' % act)
    assert s > 0, act
    e = t.find('</button>', s) + len('</button>')
    nav_rows.append(t[s:e])
    t = t[:s] + t[e:]

# шапка: добавить справа три иконки-кнопки навигации
old_head = ('<div class="head-right"> <span class="pctchip" id="hPct"></span> <span class="status">')
if old_head not in t:
    old_head = old_head.replace(' ', ' ')
    old_head = '<div class="head-right"> <span class="pctchip" id="hPct"></span> <span class="status">'
assert old_head in t, 'head-right not found'
nav_icons = {
    'strategy': '<svg class="hnav-ic" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="8" x2="21" y1="6" y2="6"/><line x1="8" x2="21" y1="12" y2="12"/><line x1="8" x2="21" y1="18" y2="18"/><line x1="3" x2="3.01" y1="6" y2="6"/><line x1="3" x2="3.01" y1="12" y2="12"/><line x1="3" x2="3.01" y1="18" y2="18"/></svg>',
    'zapretTab': '<svg class="hnav-ic" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/></svg>',
    'manageTab': '<svg class="hnav-ic" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/></svg>',
}
titles = {'strategy': 'Стратегия', 'zapretTab': 'Запрет', 'manageTab': 'Управление'}
nav_btns = ''.join(
    '<button class="hnav" data-act="%s" title="%s">%s</button>' % (a, titles[a], nav_icons[a])
    for a in ('strategy', 'zapretTab', 'manageTab')
)
t = t.replace(old_head,
    '<div class="head-right"> <span class="pctchip" id="hPct"></span> <span class="hnav-set">' + nav_btns + '</span> <span class="status">',
    1)

# CSS: иконки-кнопки в шапке
css = '''  .hnav-set { display: flex; gap: 4px; }
  .hnav { width: 24px; height: 24px; border-radius: 7px; border: none; background: var(--bg-card); color: var(--text-secondary); display: flex; align-items: center; justify-content: center; cursor: pointer; padding: 0; }
  .hnav:hover { background: var(--bg-hover); color: var(--text-primary); }
  .hnav-ic { width: 13px; height: 13px; }
'''
mi = t.find('  .lcard { background')
t = t[:mi] + css + '\n' + t[mi:]

# убрать строку-ряд «Стратегия ›» из тела меню осталась? строки strategy row уже вырезаны выше (nav_rows) —
# но у Запрет/Управление/Стратегия могли остаться cap-секции: убрать caps «Стратегия», «Запрет», «Управление» из тела меню
for cid in ('capStrategy', 'bStrategyVal', 'zStrategy'):
    pass  # caps: найдём и уберём элементы capStrategy если есть
if '<div class="cap" id="capStrategy">' in t:
    s = t.find('<div class="cap" id="capStrategy">')
    e = t.find('</div>', s) + 6
    t = t[:s] + t[e:]

io.open(p, 'w', encoding='utf-8', newline='\n').write(t)

ids = set(re.findall(r'id="([A-Za-z0-9_-]+)"', t))
used = set(re.findall(r"\$\('([A-Za-z0-9_-]+)'\)", t))
print('MISSING:', sorted(used - ids))
print('nav rows in body:', t.count('data-act="strategy"') - 1, '| hnav btns:', t.count('class="hnav"'))

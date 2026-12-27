# Локальная сборка сайта GoProof

Для запуска GoProof установите Go и возьмите
[сборку со встроенным Z3](../docs/guide/quickstart.md#single-file-cli-with-z3).
Если Z3 уже есть в `PATH`, выполните команды в своём модуле с контрактами.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

## Сборка документации

Остальные команды выполняйте из корня репозитория. Для сайта проверены uv 0.14.0
и CPython 3.13.9. MkDocs 1.6.1 и его зависимости зафиксированы в
[requirements.txt](requirements.txt). Для сборки и запуска CLI они не нужны.

```sh
uv venv --python 3.13.9 site/.venv
uv pip install --python site/.venv/bin/python -r site/requirements.txt
```

Сборка с проверкой состава и ссылок Markdown создаёт `public/goproof/`.
Каталог очищается при пересборке. Используйте результат только при коде 0.

```sh
site/.venv/bin/mkdocs build -f site/mkdocs.yml
```

Для просмотра запустите сервер и остановите его после проверки через Ctrl+C.

```sh
site/.venv/bin/python -m http.server 8765 --bind 127.0.0.1 --directory public
```

На [главной](http://127.0.0.1:8765/goproof/) переключите **With bug**
и **Fixed**. Меняются строка 14 и записанный вывод CLI. Перейдите по
**Run your first check** к первому запуску и вернитесь по логотипу
**GoProof**. Ссылка **CLI with Z3 included** ведёт к выбору бандла,
а **replay this failure** открывает шаг 4 с фиксированным входом.
Откройте [справочник CLI](http://127.0.0.1:8765/goproof/guide/cli/) напрямую.
По ссылке **32-bit overflow example** должен открыться раздел **Overflow on
two targets** с командами в тёмных блоках. Ссылка **diagnostics and exit
codes** возвращает к таблице кодов. Ссылки на файлы за пределами сайта,
например **testing a working copy**, ведут на GitHub в ветку `main`.
В [руководстве](http://127.0.0.1:8765/goproof/guide/) откройте
**Verify an AudioPlan** и проверьте переход к **Break the order**.

Префикс задаёт точка монтирования. Чтобы проверить другой путь, добавьте
к команде сборки `-d "$PWD/public/preview"` и откройте
[первый запуск](http://127.0.0.1:8765/preview/guide/quickstart/).
Ссылки и стили работают под любым префиксом. Канонические адреса, карта
сайта и метаданные для внешних ссылок используют публичный `site_url` из
[mkdocs.yml](mkdocs.yml), в том числе при локальном просмотре.

## Источники и проверка

[Сборщик](build.py) разрешает только страницы из `PAGES` и файлы из `ASSETS`.
В [mkdocs.yml](mkdocs.yml) для каждой страницы в `extra.pages` задаются
подпись в меню, заголовок вкладки и описание. [Шаблон карты](theme/sitemap.xml)
берёт адреса из того же меню. В карту не попадает перенаправление с главной,
которое создаётся при отсутствии `docs/index.md`. Дата сборки не используется
как дата правки страниц.
Пять обязательных страниц читаются из [руководства](../docs/guide/),
включая [практикум](../docs/guide/examples.md) и
[пример AudioPlan](../docs/guide/audioplan.md).
Источник главной — [docs/index.md](../docs/index.md). Файлы
`docs/guide/README.md`, `docs/guide/library.md` и `docs/guide/golangci-lint.md` попадают в меню
автоматически. В Markdown используйте относительные ссылки
на файлы с расширениями. Для внешних ресурсов указывайте полный URL.

```sh
sh site/test.sh
```

Тест работает на временной копии. Он сравнивает две сборки, меняет заголовок,
добавляет страницы и проверяет ссылки, карту сайта и отсутствие посторонних файлов.
Ожидаются отказы при потере CSS, попадании локального пути, неверном якоре
и удалении обязательной страницы. Итог успешного теста — `Site checks passed`.

## Проверка в браузере

Для проверки клавиатурной навигации и вёрстки на ширине 320, 360, 768, 961 и 1280 пикселей
запустите сервер для собранного сайта на порту 18765.

```sh
site/.venv/bin/python -m http.server 18765 --bind 127.0.0.1 --directory public
```

В другом терминале из корня репозитория запустите [проверку](check_browser.py).
Команды установят Playwright и Chromium во временный каталог. Снимки экрана
сохранятся в подкаталоге `shots`. После проверки остановите сервер.

```sh
tmp=$(mktemp -d)
uv venv --python 3.13.9 "$tmp/env"
uv pip install --python "$tmp/env/bin/python" playwright==1.66.1
export PLAYWRIGHT_BROWSERS_PATH="$tmp/browsers"
"$tmp/env/bin/playwright" install chromium --only-shell
"$tmp/env/bin/python" site/check_browser.py "$tmp/shots"
```

Для превью в соцсетях используется снимок главной размером 1200 × 630.
После изменения первого экрана проверьте `$tmp/shots/preview.png` и обновите
[картинку в теме](theme/preview.png).

## Проверка GitHub Actions без публикации

После установки зависимостей и сборки выполните из корня следующие команды.

```sh
site/.venv/bin/python site/test_workflow.py -v
site/.venv/bin/python site/check.py
site/.venv/bin/python site/test_check.py -v
```

Первый тест читает [Site](../.github/workflows/site.yml), сверяет права,
порядок шагов, путь артефакта и условие `deploy`. Он выполняет только Bash
шага `source` с подставными событиями. Сравнение в Bash различает регистр.
Остальные команды проверяют [готовый сайт](check.py) и
[примеры ошибок](test_check.py). Проверка сверяет ссылки, команды, заголовки,
описания, канонические URL, Open Graph, тип JSON-LD и состав `sitemap.xml`.
Директива `noindex` на публичной странице прерывает проверку.
На исправной сборке все три команды возвращают 0.

| Запуск Site | Проверка | Загрузка артефакта и публикация |
| --- | --- | --- |
| Pull request или push в `main` | Выполняется | Пропущены |
| Ручной из другой ветки, включая `Main`, или тега | Выполняется | Пропущены |
| Ручной из `main`, ошибка сборки или проверки | Код отличен от 0 | Пропущены |
| Ручной из `main`, всё прошло | Код 0 | Разрешены |

Для проверки отказа на копии замените якорь в справочнике. Ожидаются
код 1 и `../contracts/#absent: missing anchor`, после восстановления — код 0.

```sh
tmp=$(mktemp -d)
cp -R public/goproof "$tmp/"
sed 's/#overflow-on-two-targets/#absent/g' public/goproof/guide/cli/index.html > "$tmp/goproof/guide/cli/index.html"
rc=0
site/.venv/bin/python site/check.py "$tmp/goproof" || rc=$?
test "$rc" = 1
cp public/goproof/guide/cli/index.html "$tmp/goproof/guide/cli/"
site/.venv/bin/python site/check.py "$tmp/goproof"
rm -rf "$tmp"
```

В Site ошибка останавливает шаг сборки до загрузки `public/goproof/`.
Только после успеха `build` задание `deploy` получает права записи и публикует
артефакт `github-pages` этого же запуска без повторной сборки.

## Публикация и восстановление

1. Проверьте видимость сайта и SHA удалённой `main`. Убедитесь, что
   проверки прошли для коммита, который вы собираетесь опубликовать.
2. При первой публикации настройте источник сборки.
   В **Settings → Pages → Build and deployment → Source** выберите
   [GitHub Actions](https://docs.github.com/en/pages/getting-started-with-github-pages/using-custom-workflows-with-github-pages).
   Для окружения `github-pages` разрешите развёртывания только из ветки `main`.
3. В **Actions → Site → Run workflow** выберите `main`. Сверьте SHA запуска
   с выбранным коммитом, дождитесь успеха `build` и `deploy`. Сохраните ссылку
   на запуск, полный SHA и адрес окружения из `page_url`.
4. Откройте именно этот адрес без авторизации, если сайт публичный.
   С главной перейдите к установке и настройке плагина. Откройте вложенную
   страницу напрямую, перезагрузите, проверьте стили и ссылки на репозиторий.
   Сверьте адрес с публичной ссылкой в корневом README.
5. При сбое запишите шаг или URL, ожидаемый
   и фактический результат. Если публикации ещё не было, исправьте причину
   и повторите проверку. Для отката уже опубликованной версии подготовьте
   обратный коммит к изменениям сайта с последнего исправного SHA, сохранив
   остальные изменения проекта. После проверки и согласования с владельцем
   включите исправление в `main`, повторите ручной запуск и проверку адреса.
   Запишите способ восстановления и результат.

## Индексация после публикации

1. Откройте [sitemap.xml](https://iishabakaev.github.io/goproof/sitemap.xml)
   без авторизации. Все девять URL должны отвечать кодом 200. Сверьте каждый
   адрес с `rel="canonical"` в исходном HTML соответствующей страницы.
2. В Google Search Console выберите [ресурс с префиксом URL](https://support.google.com/webmasters/answer/34592?hl=ru)
   `https://iishabakaev.github.io/goproof/`. Владелец ресурса может отправить
   `sitemap.xml` через [отчёт о картах сайта](https://support.google.com/webmasters/answer/7451001?hl=ru).
   Тот же адрес карты подходит для [Bing Webmaster Tools](https://www.bing.com/webmasters/help/sitemaps-3b5cf6ed)
   и [Яндекс Вебмастера](https://yandex.ru/support/webmaster/ru/indexing-options/sitemap).
3. Проверьте главную и Quickstart через [проверку URL](https://support.google.com/webmasters/answer/9012289?hl=ru).
   Отдельно следите за статусом индексации страниц и показами по запросам.

GitHub Pages публикует проект в `/goproof/`. Роботы ищут
[`robots.txt` в корне хоста](https://developers.google.com/crawling/docs/robots-txt/create-robots-txt),
поэтому сборка не создаёт его в подкаталоге проекта.

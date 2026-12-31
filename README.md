# Fakturozaur

Aplikacja na Linuksa (GNOME) do wystawiania faktur i wysyłania ich do KSeF. Napisana w Go z GTK 4 i libadwaita.

![Fakturozaur: lista faktur, edytor, statystyki i firmy](docs/ekrany.png)

- **Faktury**: z VAT w złotych, zwolnione z VAT, dla klientów zagranicznych i w innych walutach (z kursem NBP z dnia przed wystawieniem, a VAT także w złotych) oraz korekty, także do faktur wystawionych poza KSeF.
- **KSeF 2.0**: faktury FA(3) w sesji interaktywnej, logowanie certyfikatem KSeF albo tokenem. UPO zostaje zapisane.
- **Uwagi na fakturze** trafiają do KSeF jako „Dodatkowe informacje”.
- **PDF** z kodem QR, po polsku, po angielsku albo w obu językach.
- **Szablony**, które tworzą szkic na żądanie albo co miesiąc. Nic nie wysyła się bez kliknięcia.
- **Zapisywanie**: szkic, klient, produkt i firma zmieniają się dopiero po „Zapisz”. Wyjście z niezapisanymi zmianami pyta, co z nimi zrobić. W trakcie pisania aplikacja trzyma osobną kopię, więc po awarii albo przypadkowym zamknięciu formularz wraca z wpisanymi danymi.
- **Cofanie** (Ctrl+Z) każdej zmiany oprócz wysłanej faktury, do zamknięcia aplikacji. W edytorze krok po kroku.
- **Tabele**: faktury, faktury przychodzące, klienci, produkty i szablony są w tabelach, które sortuje się kliknięciem nagłówka kolumny. Aplikacja pamięta sortowanie do zamknięcia.
- **Archiwum** na to, co ma zostać, ale nie jest już używane. Przycisk „Archiwum” nad tabelą pokazuje je zamiast aktywnych.
- **Produkty**: pozycję faktury wybiera się z listy produktów, wpisując część nazwy. Brakujący produkt można dodać z tego samego miejsca. Jednostka i stawka VAT wynikają z produktu, cenę można zmienić na fakturze. Produkty mogą być dla wszystkich albo tylko dla wybranych klientów i mieć kod PKWiU, który trafia na fakturę.
- **Rachunki bankowe**: firma może mieć kilka, także w jednej walucie. Faktura dostaje pierwszy rachunek w swojej walucie albo ten wybrany na niej.
- **Statystyki**: sumy, najwięksi klienci i to, co się sprzedaje. Za 12 miesięcy, rok albo wszystkie lata, przewijane strzałkami, w dowolnej walucie. Każdy miesiąc jest pokazany na tle tych samych miesięcy z innych lat. Inne waluty są przeliczane po średnim kursie NBP z dnia wystawienia faktury (albo z ostatniego dnia przed nim, gdy tego dnia nie było tabeli). Z opcją *Po inflacji* kwoty są w cenach z ostatniego miesiąca wskaźnika cen konsumpcyjnych Eurostatu (HICP) dla kraju waluty; dla GBP i USD nie ma aktualnych danych. Kursy i ceny są zapisywane w bazie.
- **Kilka firm** ze wspólnymi klientami i produktami. Firmę, która wystawia faktury, wybiera się kliknięciem na liście firm; aplikacja pamięta wybór. Kolejność firm zmienia się przeciąganiem. Pierwsza zakładka nazywa się jak wybrana firma: jej krótka nazwa albo nazwa bez formy prawnej.
- **Faktury przychodzące**: lista faktur, na których firma jest nabywcą, pobierana z KSeF przy otwarciu zakładki i przyciskiem. Po kliknięciu: sprzedawca, pozycje, termin i rachunek do zapłaty (z kopiowaniem numeru) oraz XML do zapisania. Fakturę można oznaczyć jako zapłaconą: jest wtedy wyszarzona. Niezapłacone z terminem w ciągu tygodnia mają żółty znaczek, w ciągu dwóch dni pomarańczowy, a po terminie czerwony.
- **Dostęp do KSeF**: certyfikat albo token. Token potrzebuje uprawnień „wystawianie faktur” i „przeglądanie faktur”; innych aplikacja nie używa. Ikonka chmurki przy firmie jest zielona, gdy dostęp działa (u firmy testowej pomarańczowa), czerwona z krzyżykiem, gdy KSeF odrzucił ostatnie logowanie, i szara, gdy dostępu nie ustawiono. Na liście faktur ta sama zielona chmurka oznacza fakturę w KSeF. Okno dostępu ma linki do Aplikacji Podatnika KSeF i poradników Ministerstwa Finansów.
- **Import z inFaktu**: dane firmy, rachunki, formaty numerów, klienci, produkty, faktury i korekty z oryginalnymi PDF-ami.

## Instalacja

### Pobranie

Pobierz `fakturozaur-linux-x86_64.tar.gz` (albo `aarch64` dla ARM) z [Releases](https://github.com/pies/fakturozaur/releases). **latest** jest budowane z każdej zmiany, a wersja taka jak v1.0.0 zostaje bez zmian. Potem:

    tar xzf fakturozaur-linux-x86_64.tar.gz
    cd fakturozaur-linux-x86_64
    ./install.sh

Wersje do pobrania są budowane na Ubuntu 26.04, więc działają na każdym Linuksie z GTK 4.21 i libadwaita 1.9 albo nowszymi. Najpierw przenieś folder tam, gdzie ma zostać: aplikacja uruchamia się z niego.

### Budowanie

    ./install.sh

Potrzebne są Go 1.27, kompilator C, GTK 4 i libadwaita. Pierwsze budowanie kompiluje biblioteki GTK dla Go i trwa kilka minut. Bez pakietów deweloperskich `build.sh` pobiera ich nagłówki do `.sysroot`.

### macOS

Jeszcze niesprawdzone na Macu. Z [Homebrew](https://brew.sh):

    macos/setup.sh                        # Go, GTK 4 i libadwaita
    ./build.sh -o faktury . && ./faktury  # uruchomienie na miejscu
    macos/package.sh                      # macos/out/Fakturozaur.app z GTK w środku i plik zip

Aplikacja potrzebuje wersji macOS, na której ją zbudowano, albo nowszej, i tego samego rodzaju procesora. `macos/send.sh user@host` kopiuje źródła na innego Maca.

## Gdzie są dane

- `~/.local/share/faktury/faktury.db` (na Macu `~/Library/Application Support/Fakturozaur/faktury.db`): wszystko, także wysłane XML-e. **Rób kopię zapasową tego pliku.**
- Certyfikaty, klucze i tokeny są w systemowym pęku kluczy, nie w bazie.
- Aplikacja nazywała się najpierw Faktury. Jej identyfikator (`local.pies.Faktury`), plik programu i folder danych na Linuksie zachowały tę nazwę, żeby dane i wpisy w pęku kluczy nadal się znajdowały.

## Jak działa wysyłka

Szkic nie ma numeru ani daty. Dostaje je przy wysyłce, bo KSeF traktuje fakturę z wcześniejszą datą jak wystawioną offline. Zanim cokolwiek wyjdzie, faktura jest zapisywana jako *w trakcie wysyłki*. Gdy połączenie się zerwie, aplikacja zamyka sesję i szuka faktury po jej skrócie, więc faktura nigdy nie zostanie wystawiona dwa razy. Gdy KSeF odrzuci fakturę, wraca ona do szkiców, a jej numer jest wolny.

Datę sprzedaży wybiera się z kalendarza trzech miesięcy, z bieżącym pośrodku. Pusta oznacza dzień wysyłki.

Nieobsługiwane: tryby offline, faktury zaliczkowe i końcowe, procedury marży, OSS, załączniki, księgowanie faktur przychodzących (są tylko do przeglądania).

## Testy

    go test ./internal/...
    KSEF_LIVE=1 go test ./internal/ksef -run Live -v   # wysyła wymyślone faktury do testowego KSeF i pobiera je jako sprzedawca i nabywca
    PDF_OUT=/jakiś/folder go test ./internal/pdf       # zostawia PDF-y do obejrzenia
    NBP_LIVE=1 go test ./internal/nbp                  # pyta NBP o kursy
    PRICES_LIVE=1 go test ./internal/prices            # pyta Eurostat o ceny

`TestScreens` w `internal/ui` przeklikuje aplikację i robi zrzuty ekranu; potrzebuje osobnego ekranu (szczegóły w teście). Schemat FA(3) w `internal/invoice/testdata` pochodzi z [CIRFMF/ksef-docs](https://github.com/CIRFMF/ksef-docs).

## Licencja

MIT, zob. `LICENSE`. Używane biblioteki i ich licencje są w `THIRD_PARTY.md`.

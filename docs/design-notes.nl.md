# Unraid VM-plugin — functioneel en technisch ontwerp

Datum: 14 november 2026. Status: ontwerp en acceptatie-eisen; geen geïnstalleerde of gevalideerde plugin. Werknaam en minimale ondersteunde Unraid-versie worden bij de implementatie bepaald.

## Uitgangspunten

De plugin breidt Unraids bestaande VM-beheer uit. Hij gebruikt bestaande VM-identiteiten en libvirt-configuraties en behoudt onbekende XML-elementen en Unraid-metadata. De plugin moet naast de standaard VM Manager kunnen functioneren. Het beheer van één host is de eerste ontwikkelfase; meerdere hosts volgen later.

De interface maakt duidelijk wat een draaiende VM kan veranderen, wat voorbereiding vereist en wat pas bij een volledige stop/start wordt toegepast. Een herstart binnen het gastbesturingssysteem is niet hetzelfde als de VM stoppen en opnieuw via libvirt starten.

De onderstaande opslaglimieten en intervallen zijn voorgestelde productdefaults. Ze zijn geen officiële Unraid-verplichtingen of gemeten prestaties. Ze moeten tijdens implementatie worden gevalideerd.

## 1. Navigatie en VM-organisatie

### VM-beheer

Eén herkenbare ingang voor uitgebreid VM-beheer, zonder de bestaande VM-pagina te overschrijven. Gebruik Unraids navigatie, thema's, vertaalmechanisme en sessie waar mogelijk.

| Onderdeel | Inhoud |
| --- | --- |
| Overzicht | VM-lijst, groepen, tags, favorieten, zoeken en filters op host, status, groep, gastagent en aandachtspunten. |
| Templates | Eigen templates, klonen, cloud-images en cloud-init. |
| Back-ups | Back-upsets, planning, bewaarbeleid, herstel en herstelvalidatie. |
| Taken | Wachtrij, voortgang, resultaat, fouten en eventuele herstelacties. |
| Hosts | In de eerste fase de lokale host; later meerdere hosts en verplaatsingen. |

Groepen zijn logische verzamelingen, zoals Productie, Test en Infrastructuur. Groeperen of hernoemen van een groep verplaatst geen VM-schijfbestanden. VM-UUID's zijn de identiteit; namen blijven wijzigbare labels. Bewaar gekozen weergave en filters in de browser waar passend, zodat navigatie geen bootdiskwrites veroorzaakt. Een expliciet opgeslagen groepsindeling is configuratie.

Per VM zijn er vaste tabbladen: Overzicht, Hardware, Opslag, Netwerk, Snapshots, Back-ups, Automatisering en Activiteit. De console is direct bereikbaar. Toon relevante hardware en opslag in lijsten met benoemde acties; vermijd één lang formulier voor alle functies.

Naast iedere wijzigbare instelling staan de actieve waarde, eventuele opgeslagen wijziging en toepasbaarheid. Acties krijgen context: direct toepassen, direct toepassen en bewaren, of bewaren voor de volgende stop/start. Verberg geavanceerde velden achter een consistente geavanceerde weergave, maar verberg geen lopende taken, fouten of uitgestelde wijzigingen.

### Instellingen

Instellingen bevatten hostbrede voorkeuren; VM-specifieke instellingen blijven bij de betreffende VM.

| Categorie | Instellingen |
| --- | --- |
| Algemeen | Service aan/uit, weergave, standaardgedrag en compatibiliteitsinformatie. |
| Opslag | Pool voor pluginstatus, optionele historie, back-updoelen en capaciteitslimieten. |
| Monitoring | Lokale meetgegevens aan/uit, meetinterval, RAM-limiet en bewaartermijn. |
| Logging en diagnostiek | Logniveau, RAM of pool, rotatie, tijdelijke debugmodus en handmatige export. |
| Back-ups en snapshots | Standaardschema's, bewaarbeleid en voorkeuren voor consistentie. |
| Templates en provisioning | Imagebronnen, cloud-init-standaarden en import/export. |
| Meldingen | Integratie met Unraid-notificaties, ernst en onderdrukking van herhalingen. |
| Hosts en verbindingen | In een latere fase: externe hosts, identiteit en verbindingstoegang. |

Toon bovenaan Monitoring en Logging wat actief is, waar het wordt opgeslagen en hoeveel ruimte het gebruikt. Presenteer een uitgeschakelde functie als uitgeschakeld, niet als een grafiek met nulwaarden.

## 2. Volledige functionele scope

| Onderdeel | Geplande functies |
| --- | --- |
| Dashboard | Actuele en historische CPU-, geheugen-, netwerk- en schijfgegevens, gastagentstatus, IP-adressen en opslaggebruik. |
| Live beheer | Schijfvergroting, disk-/NIC-hotplug, CPU-pinning, CPU-prioriteit en quota, schijf-I/O- en netwerklimieten, linkstatus en ondersteunde netwerkbackendwijzigingen. |
| Voorbereide uitbreiding | CPU-hotplug met vooraf ingerichte capaciteit; ballooning en memory hotplug als afzonderlijke functies. |
| Hardware | CPU-topologie, GPU/USB/PCI-passthrough, beschikbare aansluitingen en conflictdetectie. Bestaande USB- en ISO-functionaliteit benutten. |
| Back-up/herstel | Planning, bewaartermijnen, meldingen, schijven en configuratie inclusief relevante UEFI-/TPM-status, herstelwizard en herstelvalidatie. |
| Snapshots | Tijdlijn, namen en beschrijvingen, planning, ruimtegebruik en gecontroleerd samenvoegen of verwijderen. |
| Templates | Eigen templates, klonen, cloud-images en cloud-init voor gebruikers, SSH-sleutels en netwerkconfiguratie. |
| Automatisering | Startvolgorde, afhankelijkheden en beschikbaarheidscontroles met timeout. |
| Import/export | Begeleide import van schijfimages, ondersteunde configuratieconversie en VM-export. |
| Opslagverplaatsing | Later live schijfverplaatsing via ondersteunde libvirt/QEMU-operaties. |
| Meerdere hosts | Later centraal overzicht en verplaatsing van uitgeschakelde VM's. |

Live migratie tussen hosts en automatische failover zijn een afzonderlijke onderzoeksfase, geen toegezegde ondersteuning. GPU-/PCI-hotplug wordt niet algemeen aangeboden zonder aantoonbare ondersteuning van apparaat, gast en topologie. Machine-type, firmware en CPU-model krijgen in beginsel een stop/start-workflow.

Snapshot is geen onafhankelijke back-up. Live schijfvergroting gebruikt de actieve hypervisor; nooit `qemu-img resize` op een draaiende VM-schijf. Partitie- en bestandssysteemgroei in de gast is een afzonderlijke stap. Schijfverkleining is geen algemene liveactie.

## 3. Opslagbeleid: bootdisk sparen

De pluginmanager noemt `/boot/config/plugins/<naam>` als locatie voor pluginconfiguratie en vermeldt expliciet dat schrijfacties beperkt moeten worden. Dat is geen geschikte locatie voor continue logging, meetgegevens of een actieve database. [Pluginmanager, broncode](https://github.com/unraid/webgui/blob/99e39027fbd50cf8c3768da0464bdd8de754a7f7/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L99)

Unraids documentatie beschrijft tijdelijke standaardlogs, een afzonderlijke kopie van syslog bij normaal afsluiten en optioneel continu spiegelen naar de bootdisk. Een periodieke RAMlog-flush naar USB mag dus niet als automatische aanname in het ontwerp worden gebruikt. [Unraid logging](https://docs.unraid.net/unraid-os/troubleshooting/diagnostics/capture-diagnostics-and-logs/)

| Gegeven | Bestemming | Schrijfgedrag |
| --- | --- | --- |
| Pluginpakket en manifest | Standaard pluginlocaties | Installatie en updates; geldige lokale pakketten hergebruiken. |
| Kleine instellingen | `/boot/config/plugins/<naam>/` | Alleen na expliciet toepassen en alleen bij een inhoudelijke wijziging; atomair opslaan. |
| PID, locks, sockets en caches | Gevalideerde vluchtige runtime-opslag | Geen periodieke kopie naar de bootdisk. |
| Gewone pluginlogs | Standaard RAM | Begrensde rotatie; niet automatisch naar de bootdisk kopiëren. |
| Lokale meetgegevens | Standaard RAM | Begrensde ringbuffer; optionele historie op een geselecteerde pool. |
| Duurzame taakregistratie | Geselecteerde pool | Alleen noodzakelijke toestandsovergangen van beheertaken. |
| Back-ups en exportbestanden | Expliciet gekozen gegevensopslag | Eigen capaciteitscontrole; geen bootdisk als back-updoel. |

Geen database, WAL-bestand, pollingcache, voortgangsteller, heartbeat, debugdump of tijdreeks onder `/boot`. Een poolpad wordt gecontroleerd op werkelijke mount en achterliggende opslag, inclusief symlinks en bind mounts. Alleen de tekst van een pad controleren is onvoldoende. Een verdwenen mount mag niet leiden tot het aanmaken van een gelijknamige map op de onderliggende rootfilesystem.

Bij onbeschikbare opslag: optionele historie pauzeren en begrensd in RAM verdergaan; geen onbeperkte achterstand opbouwen en nooit naar de bootdisk uitwijken. Voor taken die duurzame registratie nodig hebben, geen nieuwe wijzigingen starten totdat de opslag beschikbaar is. Reeds lopende QEMU-taken worden per operatietype afgehandeld en na herstel opnieuw vastgesteld, niet blind herhaald.

Schijfgroottes en statistieken worden waar mogelijk via libvirt of bestaande kernelstatistieken gelezen. Monitoring voert geen voortdurende volledige directoryscans, SMART-opvragen of controles uit die slapende schijven onnodig wekken. Bij structurele historieopslag heeft een reeds actieve SSD/NVMe-pool de voorkeur.

## 4. Logging en lokale meetgegevens

### Voorgestelde defaults

- Lokale statistieken: aan, iedere 60 seconden, maximaal 24 uur in een begrensde RAM-buffer.
- De totale gegevensbuffers krijgen een harde bovengrens van 64 MiB; dit is geen claim over het volledige procesgeheugen. Onder druk eerst oudere meetpunten afbouwen.
- Extra actuele verversing alleen voor zichtbare pagina's; één gedeelde collector, niet een collector per browsertab. Snellere UI-metingen vervangen niet vanzelf het historie-interval.
- Historie over herstarts: uit. Bij inschakelen kiest de gebruiker een gemounte pool; startwaarden zeven dagen en maximaal 256 MiB voor historie, inclusief databasebijbestanden.
- Poolhistorie: gegevens gebundeld opslaan, bijvoorbeeld iedere vijf minuten; alleen als er nieuwe gegevens zijn. Een crash kan de laatste buffer verliezen. Deze afweging geldt voor statistieken, niet voor noodzakelijke taakregistratie.
- Gewone logs: alleen waarschuwingen en fouten, in RAM, maximaal 8 MiB binnen het totale bufferbudget. Herhaalde identieke fouten samenvoegen en het aantal melden.
- Debug: uit; handmatig inschakelbaar voor maximaal vijftien minuten, daarna automatisch terug naar het vorige niveau. Ook debug blijft begrensd.
- Optionele verzending van pluginmeldingen naar systeem-syslog: standaard uit. Alleen beperkt en met uitleg dat Unraids eigen mirroring- en remote-sysloginstellingen dan bepalen waar die berichten terechtkomen.
- Externe gebruikstelemetrie: niet implementeren. Meetgegevens blijven lokaal. Updates, expliciete image-downloads en door de gebruiker ingestelde meldingen/hostverbindingen zijn afzonderlijke netwerkfuncties.

### Schakelaars

De gebruiker kan lokale statistieken volledig uitschakelen. Dat stopt ook de achtergrondcollector en opslag, niet alleen de grafiek. Actuele waarden kunnen dan op verzoek worden geladen. Ook optionele historie, gewone logging, debug en notificaties hebben afzonderlijke bediening. Bestaande historie wordt bij uitschakelen niet heimelijk gewist; wissen is een afzonderlijke actie.

Noodzakelijke VM-operatiestatus is geen uitschakelbare gebruikstelemetrie. Een wijziging of back-up moet zijn actieve toestand en herstelgegevens kunnen bewaren. Deze minimale administratie blijft op de geselecteerde pool; het ontbreken ervan blokkeert de betreffende beheertaken. Foutmeldingen van een zojuist uitgevoerde handeling blijven zichtbaar, ook als gewone logging uitstaat.

Logvelden gebruiken een beperkte lijst toegestane gegevens. Geen wachtwoorden, tokens, cloud-init-secrets, privésleutels, pairinggegevens of volledige VM-XML in gewone logs. Externe commandouitvoer wordt begrensd en gefilterd. Een diagnostiekexport wordt in RAM opgebouwd en naar de browser gestreamd of expliciet op een pool bewaard. Redactie en een inhoudsoverzicht zijn onderdeel van de export; geen automatische upload.

De plugin wijzigt nooit zelfstandig de globale Unraid-sysloginstellingen. Ook kan hij niet garanderen dat het besturingssysteem of andere plugins geen USB-writes uitvoeren. De eigen runtimepaden en berichten moeten afzonderlijk meetbaar blijven.

## 5. Betrouwbare wijzigingen en herstel

Gebruik libvirt als primaire beheerinterface. Lees de actieve en opgeslagen configuratie apart, wijzig alleen de bedoelde velden en controleer beide uitkomsten. Een gecombineerde wijziging is niet automatisch een transactie: een geslaagde liveactie met mislukte permanente opslag moet zichtbaar als gedeeltelijk voltooid worden gemeld.

Per VM en betrokken opslagresource worden wijzigingen geserialiseerd. De standaard VM Manager houdt zich niet aan pluginlocks; daarom voor iedere operatie de actuele toestand opnieuw lezen, afwijkingen detecteren en na afloop verifiëren. Geen volledige configuratie overschrijven met een oude UI-snapshot.

Leg op de pool vóór een wijziging de intentie en identiteit vast en na verificatie het resultaat. Bewaar taakidentiteiten, noodzakelijke herstelmetadata en configuratierevisies alleen zo lang als nodig; voortgangspolls blijven vluchtig. Verwijder nooit herstelgegevens van een nog onbesliste taak vanwege een algemene retentielimiet. Is de taakopslag vol, dan geen nieuwe wijziging starten.

Na een crash eerst VM-, schijf- en libvirt-toestand reconstrueren. Een onduidelijk uitgevoerde resize, detach, restore of pivot wordt niet automatisch opnieuw uitgevoerd. Een succesvolle API-respons is onvoldoende als de gast de wijziging nog moet bevestigen; controleer events en de actuele toestand. [Libvirt detach](https://libvirt.org/manpages/virsh.html#detach-device)

## 6. Pluginintegratie en distributie

De officiële documentatie reserveert plugins juist voor functies die directe OS-/WebGUI-integratie nodig hebben. Dit ontwerp valt daaronder. Onderstaande eisen combineren het onderzochte pluginprotocol met eigen kwaliteitskeuzes; ze vormen geen verklaring dat een nog te bouwen plugin al is goedgekeurd door Community Applications. [Unraid plugins](https://docs.unraid.net/unraid-os/using-unraid-to/customize-your-experience/plugins/)

- Installatie, updates en verwijderen via Plugin Manager en een geldige `.plg`; naam, versie en stabiele update-URL correct invullen.
- WebGUI-bestanden en assets onder de eigen pluginmap; geen wijzigingen in Unraids kernbestanden, kernel of meegeleverde libvirt/QEMU-pakketten.
- Minimale OS-versie en afhankelijkheden expliciet vastleggen na verificatie. Per functie ook runtime-capabilities controleren. Onbekende combinaties niet als getest presenteren.
- Downloads over HTTPS met checksumcontrole; SHA-256 gebruiken op ondersteunde Plugin Manager-versies. De onderzochte manager ondersteunt een `SHA256`-element. [Pluginmanager](https://github.com/unraid/webgui/blob/99e39027fbd50cf8c3768da0464bdd8de754a7f7/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L468)
- Herhaald installeren bij boot is idempotent. Service pas activeren wanneer benodigde libvirt- en opslagvoorwaarden aanwezig zijn. Gebruik passende Unraid-events voor mount/unmount en servicebeheer.
- Bij stoppen of updaten geen nieuwe taken aannemen; actieve taken per type veilig afronden of als nog lopend registreren. Unraid shutdown niet onbeperkt blokkeren.
- Verwijderen ruimt eigen service, timers, hooks en runtimebestanden op en wist geen VM's, schijven of back-ups. Persistente gegevens verwijderen is een afzonderlijke gebruikersactie.
- Gebruik de bestaande login- en CSRF-beveiliging, server-side invoervalidatie en correcte HTML-escaping. De browser krijgt geen vrij invulbare shellcommando's of algemene root-exec-API.
- Eigen frontend-assets lokaal leveren; geen CDN nodig voor normaal beheer. Ondersteun Unraid-thema's, toetsenbordbediening, vertaling en duidelijke foutmeldingen.
- Publicatiemetagegevens, licentie, changelog en supportinformatie verzorgen. Actuele Community Applications-publicatievoorwaarden controleren vóór indiening; plaatsing is geen automatische uitkomst van een geldig `.plg`.

## 7. Acceptatie vóór vrijgave

1. Een idle-run en monitoring-run veroorzaken geen pluginwrites naar de bootdisk; flashinstellingen blijven inhoudelijk en qua schrijftijd onveranderd. Meet eigen writes en onderscheid ze van OS- en andere pluginactiviteit.
2. Een ongewijzigde instellingenpagina toepassen schrijft niets. Een echte configuratiewijziging wordt één keer veilig opgeslagen. Het normale Plugin Manager-installatie/updategedrag blijft hiervan apart.
3. Meetgegevens en logging uitschakelen stopt hun producers en bestandswrites. VM-beheer en noodzakelijke operatiecontrole blijven correct werken.
4. Een foutstorm, grote commandouitvoer, veel VM's en meerdere browsertabs overschrijden de buffer- en opslaglimieten niet.
5. Een ontbrekende, volle of verwijderde pool leidt niet tot bootdiskfallback, rootfilesystemgroei of blind opnieuw uitvoeren van een taak.
6. Test crashpunten rond intentie, live uitvoering, permanente configuratie en verificatie. Toon gedeeltelijke of onzekere resultaten en herstel gecontroleerd.
7. Test installatie, herinstallatie bij boot, update, verwijderen, safe mode en het starten/stoppen van array en VM-service op de daadwerkelijk ondersteunde Unraid-versies.
8. Verifieer live wijzigingen met geschikte Linux- en Windows-gasten. Een geslaagde libvirt-aanroep alleen is geen volledige gastvalidatie.
9. Een back-up wordt pas als herstelbaar geclaimd na een gecontroleerde hersteltest, inclusief relevante UEFI-/TPM-status.
10. Controleer UI op de ondersteunde thema's en schermmaten; gebruikers moeten VM-instellingen, globale instellingen, taken en actieve/uitgestelde wijzigingen zonder uitleg kunnen onderscheiden.
11. Controleer de diagnostiekexport op secrets en persoonsgegevens en het netwerkverkeer op onverwachte externe telemetrie.

## 8. Ontwikkelvolgorde

1. Basis: pluginlevenscyclus, opslagbeleid, instellingen, VM-inventaris, taakregistratie en capabilitydetectie.
2. Dagelijks beheer: VM-organisatie, dashboard en de eerste livewijzigingen met verificatie.
3. Bescherming: back-up, herstel, snapshotbeheer en planning.
4. Provisioning: templates, cloud-init, import/export en startafhankelijkheden.
5. Uitbreiding: geavanceerde CPU/RAM-hotplug, live schijfverplaatsing en meerdere hosts.

Er is in deze onderzoeksfase geen Unraid-host gewijzigd. De broncode-inspectie is uitgevoerd op de publieke WebGUI-commit `99e39027fbd50cf8c3768da0464bdd8de754a7f7`; die is geen bewijs voor de exacte code of mogelijkheden van een specifieke geïnstalleerde Unraid-release.

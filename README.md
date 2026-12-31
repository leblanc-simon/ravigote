# Ravigote

CLI qui met à jour les dépendances d'une liste de projets : elle lance un script de mise à jour et les tests dans ses propres clones, pousse une branche, ouvre la merge request et la merge si la CI est verte.

Claude écrit le script une fois par projet, en lecture seule. Vous le relisez et le validez. Ravigote le rejoue ensuite sans IA.

> **État** : la chaîne complète, merge compris, a fonctionné sur un vrai dépôt GitHub. GitLab n'a été essayé que sur une forge simulée.

## Installation

Prérequis : Go 1.27 (pour compiler), `git`, `bash`, un accès SSH ou HTTPS sans question à vos dépôts. Facultatifs : [Claude Code](https://claude.com/claude-code) 2.1.358 ou plus récent pour générer les scripts, Docker pour isoler l'exécution.

```bash
go build -o ravigote . && install -m 755 ravigote ~/.local/bin/
```

## Premier projet, pas à pas

1. Ajouter le projet, par son URL ou par le chemin d'un dépôt local :

   ```bash
   ravigote add ~/dev/mon-projet --test "composer install && composer test" --tag symfony
   ```

   Sans argument, `ravigote add` ouvre un explorateur : `→` et `←` pour naviguer, `espace` pour cocher, `entrée` pour ajouter. La sélection est conservée d'un dossier à l'autre. Il s'ouvre à côté du dépôt courant, ou dans le dossier courant. Les options, comme `--test` ou `--tag`, s'appliquent à tous les projets cochés.

2. Faire écrire le script, le relire et l'accepter :

   ```bash
   ravigote script mon-projet
   ```

   Sans nom, `ravigote script` propose la liste des projets, où ceux qui n'ont pas encore de script sont déjà cochés, puis les traite l'un après l'autre. À chaque relecture, vous pouvez passer au suivant ou arrêter la série ; les scripts déjà acceptés sont conservés.

   Avant d'accepter, « Discuter avec Claude » permet de poser une question ou de demander un changement, autant de fois que nécessaire. Claude reste en lecture seule et seul le script accepté est enregistré. Chaque message est un nouvel appel, limité par `max_budget_usd` ; le coût cumulé est affiché. La discussion n'est pas conservée.

   Sans Claude, `ravigote script mon-projet --edit` part d'un modèle.

3. Simuler. Rien n'est commité ni poussé :

   ```bash
   ravigote check mon-projet
   ```

4. Fournir le jeton, puis lancer la mise à jour :

   ```bash
   export GITLAB_TOKEN=…
   ravigote update mon-projet
   ```

5. Une fois en confiance, merger automatiquement quand la CI est verte :

   ```bash
   ravigote update mon-projet --until merge
   ```

   Pour que ce soit le comportement habituel du projet, mettre `until: merge` dans la configuration. Voir [Merge automatique](#merge-automatique).

Avec un cron : `ravigote update --tag symfony`. Le code de sortie est non nul si au moins un projet a échoué.

## Configuration

`~/.config/ravigote/config.yaml`, modifiable à la main. Les commandes conservent vos commentaires.

```yaml
branch: ravigote/deps
parallel: 2
timeout: 30m # par projet, script et tests compris
ci_timeout: 45m # attente de la CI avant merge

claude:
  model: "" # vide : modèle par défaut
  max_budget_usd: 1

forges:
  gitlab.example.com:
    type: gitlab
    token_env: GITLAB_TOKEN # nom de la variable, jamais le jeton
    # api: https://gitlab.example.com/api/v4   (facultatif)

projects:
  - name: mon-projet
    url: git@gitlab.example.com:groupe/mon-projet.git
    target: main
    image: "" # image Docker ; vide : exécution sur l'hôte
    test: composer install && composer test
    tags: [symfony]
    until: mr # branch | mr | merge
```

| Contenu | Emplacement |
|---|---|
| Scripts | `~/.config/ravigote/scripts/<nom>.sh` |
| Clones de travail | `~/.cache/ravigote/repos/<nom>` |
| Derniers résultats | `~/.local/state/ravigote/state.json` |
| Logs | `~/.local/state/ravigote/logs/<nom>-<date>.log` |

`XDG_CONFIG_HOME`, `XDG_CACHE_HOME` et `XDG_STATE_HOME` sont respectées. Les logs ne sont pas purgés.

Si l'hôte de l'URL est un alias de votre `~/.ssh/config`, renseignez `api` : l'adresse de l'API ne peut pas en être déduite.

## Merge automatique

`until: merge` demande une CI qui se lance **sur les MR**. Un workflow déclenché seulement par les tags ou par la branche cible ne suffit pas : Ravigote ne merge jamais sans CI.

Les merges commencent une fois tous les projets de la commande livrés. Pour chacun, Ravigote lit l'état de la CI toutes les 15 secondes, puis :

| Situation | Résultat affiché |
|---|---|
| CI réussie à deux lectures de suite, pour le commit poussé | `mergé` |
| CI en échec | `CI non verte` |
| Aucune CI pour ce commit après 2 minutes | `CI non verte` |
| CI toujours en cours après `ci_timeout` | `CI non verte` |
| Refus de la forge : approbation requise, conflit, commit ajouté entre-temps | `MR ouverte`, avec le motif |
| `--major` | `MR ouverte`, jamais de merge |
| `Ctrl+C` pendant l'attente | `MR ouverte` |

Sauf dans le premier cas, la MR reste ouverte. Le code de sortie est non nul quand un merge attendu n'a pas eu lieu ; `--major` n'est pas concerné. Relancer la commande reprend la MR existante.

- Aucune protection de la forge n'est contournée.
- **GitHub** : la méthode est la première autorisée par le dépôt, dans l'ordre merge, squash, rebase. Des contrôles tous ignorés (`skipped`) ou neutres ne comptent pas comme une CI réussie.
- **GitLab** : un pipeline bloqué sur une action manuelle, annulé ou ignoré n'est pas vert. Les projets qui utilisent les *merged results pipelines* ne sont pas mergés : leur pipeline porte sur un autre commit que celui poussé, et compte comme absent.
- La branche de travail n'est pas supprimée après le merge, sauf si la forge est réglée pour le faire.

## Droits des jetons

Le push utilise votre accès Git habituel. Le jeton sert à chercher et à ouvrir la MR, à lire la CI et à merger. Il n'est pas demandé avec `until: branch`.

| Forge | Jusqu'à la MR | Pour merger, en plus |
|---|---|---|
| GitLab | Portée `api`, rôle Developer ou supérieur | Avoir le droit de merger dans la branche cible ; une branche protégée le réserve souvent au rôle Maintainer |
| GitHub, jeton classique | `repo` | Rien de plus |
| GitHub, jeton *fine-grained* | « Pull requests : read and write » | « Contents : read and write » et « Commit statuses : read » |

Pour merger sur GitHub, **préférez un jeton classique**. La documentation de GitHub n'indique aucun droit *fine-grained* pour lire les *check runs*, c'est-à-dire les résultats de GitHub Actions. Avec un tel jeton, cette lecture peut être refusée, surtout sur un dépôt privé : la MR reste alors ouverte et le motif est affiché. Un jeton classique `repo` donne en revanche accès à tous vos dépôts : fixez-lui une date d'expiration.

Pour ne pas laisser le jeton dans l'historique du shell :

```bash
read -rs GITHUB_TOKEN && export GITHUB_TOKEN
```

Un jeton n'est jamais partagé d'office entre deux hôtes : le premier GitLab ajouté lit `GITLAB_TOKEN`, les suivants `GITLAB_TOKEN_<HÔTE>`.

## Risques d'exécution

**Sans `image`, le script et les tests s'exécutent avec tous vos droits.** Installer ou tester des dépendances peut exécuter du code tiers, qui pourrait alors lire vos fichiers, utiliser votre agent SSH ou inspecter vos autres processus. Ravigote retire les jetons de l'environnement qu'il transmet, mais ce n'est pas un cloisonnement.

**Avec `image`**, ils s'exécutent dans un conteneur jetable, avec votre identifiant d'utilisateur, le clone monté sur `/work` et `.git` en lecture seule. Le réseau reste ouvert. L'image doit contenir `bash` et les outils du projet.

**Relisez toujours le script proposé** : le contenu du dépôt peut influencer Claude. Aucune option ne permet de sauter cette étape. Un script qui contient des caractères invisibles est refusé.

Les logs contiennent la sortie du script et des tests. Les jetons des forges y sont masqués, pas les autres secrets que vos commandes afficheraient.

## Garanties

- Votre dossier de travail n'est jamais modifié.
- Si la branche distante contient un commit sans la mention `Ravigote: minor` ou `Ravigote: major`, elle n'est pas touchée. Un commit poussé pendant l'exécution fait échouer le push.
- Seuls les fichiers déjà suivis sont commités ; les nouveaux fichiers sont signalés.
- Tests en échec : rien n'est commité ni poussé.
- Le merge transmet à la forge le commit vérifié : si la branche a changé entre-temps, la forge refuse.

## Choix faits là où le cahier des charges laissait une marge

- **Pas de commande de test** : `update` refuse de livrer. `test: "true"` l'autorise explicitement. `check` continue et le signale.
- **Pas de script** : compte comme un échec pour le code de sortie, afin qu'un cron ne l'ignore pas.
- **`check`** ne modifie pas le « dernier résultat », qui reste celui de `update`.
- **`remove`** conserve le script, le clone et les logs. `add` prévient si un script existe déjà pour le nom choisi.
- **`until`** vaut `mr` par défaut.
- **MR existante** : elle est réutilisée sans modifier sa description, que vous avez pu retoucher. Après un passage à `--major`, la description peut donc encore indiquer `minor` ; la mention du commit fait foi.
- **Plus rien à mettre à jour alors qu'une ancienne branche existe** : elle est signalée, pas supprimée.
- **Script ou tests qui utilisent Git** (commit, index) : le projet s'arrête en erreur.
- **Sous-modules** : ni initialisés, ni mis à jour. Leurs dossiers sont vidés, car un dépôt piégé placé là par un script pourrait faire exécuter une commande par Git sur l'hôte.
- **Conteneur** : `HOME=/tmp` est défini en plus de `MAJ_LEVEL`, car les gestionnaires de paquets ont besoin d'un dossier personnel accessible en écriture. Aucune autre valeur n'est transmise.
- **Identifiants dans une URL** : retirés par `add`, refusés dans la configuration.
- **Merge refusé ou CI non verte** : compte comme un échec pour le code de sortie, même si la MR est bien ouverte.
- **Erreurs passagères de la forge pendant l'attente** : l'attente continue, et s'arrête à la cinquième lecture en erreur de suite.
- **Plusieurs projets cochés** (explorateur ou `--scan`) : si l'un ne peut pas être ajouté, les autres le sont quand même, et le code de sortie est non nul. Avec des chemins ou des URL en argument, c'est tout ou rien.
- **`--scan`** ignore les dossiers `node_modules` et `vendor`, ainsi que les worktrees et les sous-modules.

## Développement

```bash
gofmt -l . && go vet ./... && go test ./...
```

Les tests n'utilisent que des dépôts temporaires, un faux `claude`, un faux `docker` et une forge simulée. Les textes affichés sont dans `internal/i18n/locales/fr.yaml`, avec des clés en anglais.

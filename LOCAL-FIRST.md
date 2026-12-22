# Local First — mode à la demande

- Sans demande explicite « Local First », conserver le fonctionnement habituel et les règles du projet.
- « Local First » : valider le projet courant avant push avec ses contrôles natifs pertinents (tests, lint/typecheck, build).
- « Local First complet » : ajouter la recette intégrée, E2E et Docker s'ils existent et sont autorisés.
- Vérifier le SHA et l'état Git. Le bundle distant contient uniquement HEAD commité, pas les changements non commités. Un dry-run ou un autre SHA ne vaut pas validation. Ne pas commiter ni pousser sans autorisation.
- Réutiliser les scripts existants et les preuves pertinentes du même SHA ; corriger les blocages réels. Si aucun contrôle n'est applicable, le signaler.
- Utiliser le lanceur mutualisé approuvé par le propriétaire si le projet et le workflow figurent dans son allowlist ; ne pas supposer qu'ils y figurent. Sinon, contrôles natifs non privilégiés ou signalement du blocage.
- Act actuel : exécution manuelle par l'opérateur uniquement tant que son isolation n'est pas qualifiée. Aucun sudo, accès au socket Docker, contournement, modification d'allowlist, secret de production, code non fiable, release ou déploiement par l'agent.
- Conserver les gates, protections et règles métier. GitHub Actions reste le contrôle indépendant lorsqu'il est requis. Aucun push, merge ou déploiement sans autorisation.
- Restituer SHA, commandes, résultats, tests non exécutés et verdict.

Référence opérationnelle : documentation Local First fournie par le propriétaire dans son environnement privé.

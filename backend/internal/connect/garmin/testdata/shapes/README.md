Synthetic items (D454, D468); every value and id is invented. The permission notice uses the
`userPermissionsChange` envelope and the deregistration uses `deregistrations`. `hrv-1.json` and
`sleep-1.json` follow the outer structure the owner observed on 24 Dec (key names and JSON types only);
their inner shapes (`hrvValues`, `sleepLevelsMap`, `validation`, the local offset) are assumed per D468
(A1 to A6, listed in `sleep_hrv_test.go`) until the owner's `failed-*.json` arrive. Every `*.json` here,
including any `failed-hrv-*.json` or `failed-sleep-*.json`, must parse for the kind its name starts with.

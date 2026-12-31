"""MediaController check for the disposable API 35 emulator only."""


def heart(shell, wait, label, press=False):
    def probe():
        result = shell("am", "broadcast", "--user", "0", "-n", "io.solarae.ares/.SessionProbe",
                       "--es", "expect", label, "--ez", "press", str(press).lower())
        return "found-" + label in result
    wait(("press " if press else "observe ") + "MediaSession " + label, probe, 20)

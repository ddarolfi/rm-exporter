<script lang="ts">
    import {
        Alert,
        Button,
        P,
        Input,
        Label,
        Spinner,
        Footer,
        A,
    } from "flowbite-svelte";
    import {
        ArrowRightOutline,
        InfoCircleSolid,
        TabletSolid,
    } from "flowbite-svelte-icons";
    import {
        Connect,
        IsHostValid,
        IsIpValid,
        KeyFileDialog,
        GetAppVersion,
    } from "../../wailsjs/go/main/App.js";
    import { backend } from "../../wailsjs/go/models.js";
    import { push } from "svelte-spa-router";
    import { BrowserOpenURL } from "../../wailsjs/runtime/runtime.js";

    const source = "https://github.com/chopikus/rm-exporter";
    let version = $state("");

    GetAppVersion().then((v: string) => {
        version = v;
    });

    type Mode = "ssh" | "usb";
    type AuthMethod = "password" | "key";

    let mode: Mode = $state("ssh");
    let authMethod: AuthMethod = $state("password");

    // SSH
    let sshHost: string = $state("");
    let sshPort: number = $state(22);
    let sshUser: string = $state("root");
    let sshPassword: string = $state("");
    let sshKeyPath: string = $state("");
    let sshPassphrase: string = $state("");
    let apiPort: number = $state(80);
    let enableWebInterface: boolean = $state(true);
    let strictHostKey: boolean = $state(false);
    let showAdvanced: boolean = $state(false);

    // USB
    let rmIp: string = $state("10.11.99.1");

    let isHostValid: boolean = $state(true);
    let isRmIpValid: boolean = $state(true);
    let loading: boolean = $state(false);
    let show_error: boolean = $state(false);
    let error_message: string = $state("");

    $effect(() => {
        if (sshHost) {
            IsHostValid(sshHost).then((result: boolean) => (isHostValid = result));
        }
    });

    $effect(() => {
        if (rmIp) {
            IsIpValid(rmIp).then((result: boolean) => (isRmIpValid = result));
        }
    });

    function buildConfig(): backend.ConnectionConfig {
        if (mode === "usb") {
            return backend.ConnectionConfig.createFrom({
                mode: "usb",
                address: rmIp.trim(),
            });
        }
        return backend.ConnectionConfig.createFrom({
            mode: "ssh",
            ssh: {
                host: sshHost.trim(),
                port: Number(sshPort) || 22,
                user: sshUser.trim() || "root",
                password: authMethod === "password" ? sshPassword : "",
                keyPath: authMethod === "key" ? sshKeyPath : "",
                passphrase: authMethod === "key" ? sshPassphrase : "",
                apiPort: Number(apiPort) || 80,
                enableWebInterface,
                strictHostKey,
            },
        });
    }

    function validate(): string | null {
        if (mode === "usb") {
            return isRmIpValid ? null : "The IP address is not valid.";
        }
        if (!sshHost.trim()) {
            return "Enter the tablet's hostname or IP address.";
        }
        if (!isHostValid) {
            return "The host is not a valid hostname or IP address.";
        }
        if (authMethod === "password" && !sshPassword) {
            return "Enter the SSH password (tablet: Settings → Help → About → Copyrights and licenses).";
        }
        if (authMethod === "key" && !sshKeyPath) {
            return "Choose a private key file, or switch to password authentication.";
        }
        return null;
    }

    function onNext() {
        if (loading) {
            return;
        }
        show_error = false;

        const problem = validate();
        if (problem) {
            error_message = problem;
            show_error = true;
            return;
        }

        loading = true;
        Connect(buildConfig())
            .then((_: any) => push("/files"))
            .catch((err: Error) => {
                error_message = err.toString().replace(/^Error: /, "");
                show_error = true;
            })
            .finally(() => {
                loading = false;
            });
    }

    async function onPickKey() {
        const path = await KeyFileDialog();
        if (path) {
            sshKeyPath = path;
        }
    }

    const onSourceClick = () => {
        BrowserOpenURL(source);
    };
</script>

{#key show_error}
    {#if show_error}
        <Alert
            color="red"
            dismissable={true}
            class="border-t-4 top-0 absolute left-1/2 transform -translate-x-1/2 w-full z-10"
        >
            <div class="flex items-center gap-1">
                <InfoCircleSolid class="w-5 h-5" />
                <span class="text-lg font-medium"
                    >Couldn't connect to reMarkable!</span
                >
            </div>
            <p class="mt-2 mb-4 text-sm whitespace-pre-wrap break-words">
                {error_message}
            </p>
        </Alert>
    {/if}
{/key}

<main class="flex flex-col h-full justify-center items-center content-center">
    <P size="3xl">rm-exporter</P>

    <!-- connection method -->
    <div class="flex gap-2 my-4">
        <button
            class="px-4 py-2 rounded-lg text-sm font-medium border {mode === 'ssh'
                ? 'bg-primary-700 text-white border-primary-700'
                : 'border-gray-300 text-gray-700 dark:text-gray-300 dark:border-gray-600'}"
            on:click={() => (mode = "ssh")}>SSH (no cable)</button
        >
        <button
            class="px-4 py-2 rounded-lg text-sm font-medium border {mode === 'usb'
                ? 'bg-primary-700 text-white border-primary-700'
                : 'border-gray-300 text-gray-700 dark:text-gray-300 dark:border-gray-600'}"
            on:click={() => (mode = "usb")}>USB cable</button
        >
    </div>

    {#if mode === "ssh"}
        <div class="flex flex-col w-full max-w-md gap-3 px-6">
            <Label class="space-y-1">
                <span>Tablet hostname or IP</span>
                <Input
                    placeholder="e.g. 192.168.1.42 or remarkable.local"
                    size="sm"
                    bind:value={sshHost}
                    color={!sshHost || isHostValid ? "base" : "red"}
                >
                    <TabletSolid slot="left" class="w-4 h-6" />
                </Input>
            </Label>

            <div class="grid grid-cols-2 gap-3">
                <Label class="space-y-1">
                    <span>SSH user</span>
                    <Input size="sm" bind:value={sshUser} placeholder="root" />
                </Label>
                <Label class="space-y-1">
                    <span>SSH port</span>
                    <Input
                        type="number"
                        size="sm"
                        bind:value={sshPort}
                        placeholder="22"
                    />
                </Label>
            </div>

            <div class="flex gap-2 items-center text-sm">
                <span class="text-gray-600 dark:text-gray-400"
                    >Authentication:</span
                >
                <label class="flex items-center gap-1">
                    <input
                        type="radio"
                        name="auth"
                        value="password"
                        checked={authMethod === "password"}
                        on:change={() => (authMethod = "password")}
                    /> Password
                </label>
                <label class="flex items-center gap-1">
                    <input
                        type="radio"
                        name="auth"
                        value="key"
                        checked={authMethod === "key"}
                        on:change={() => (authMethod = "key")}
                    /> Private key
                </label>
            </div>

            {#if authMethod === "password"}
                <Label class="space-y-1">
                    <span>SSH password</span>
                    <Input
                        type="password"
                        size="sm"
                        bind:value={sshPassword}
                        placeholder="Shown on the tablet in Settings → Help → About"
                    />
                </Label>
            {:else}
                <Label class="space-y-1">
                    <span>Private key file</span>
                    <div class="flex gap-2">
                        <Input
                            size="sm"
                            bind:value={sshKeyPath}
                            placeholder="~/.ssh/id_ed25519"
                        />
                        <Button size="sm" color="alternative" on:click={onPickKey}
                            >Choose…</Button
                        >
                    </div>
                </Label>
                <Label class="space-y-1">
                    <span>Key passphrase (optional)</span>
                    <Input type="password" size="sm" bind:value={sshPassphrase} />
                </Label>
            {/if}

            <button
                class="text-xs text-primary-600 dark:text-primary-400 self-start mt-1"
                on:click={() => (showAdvanced = !showAdvanced)}
            >
                {showAdvanced ? "Hide advanced options" : "Advanced options"}
            </button>

            {#if showAdvanced}
                <div class="grid grid-cols-2 gap-3">
                    <Label class="space-y-1">
                        <span>Tablet API port</span>
                        <Input type="number" size="sm" bind:value={apiPort} />
                    </Label>
                    <div class="flex flex-col gap-2 justify-end pb-1 text-xs">
                        <label class="flex items-center gap-2">
                            <input type="checkbox" bind:checked={enableWebInterface} />
                            <span>Auto-enable web interface</span>
                        </label>
                        <label class="flex items-center gap-2">
                            <input type="checkbox" bind:checked={strictHostKey} />
                            <span>Strict host key checking</span>
                        </label>
                    </div>
                </div>
            {/if}

            <P size="xs" class="text-gray-500 dark:text-gray-400">
                Every request is tunnelled over SSH, so the tablet's web interface
                never has to be reachable from this computer.
            </P>
        </div>
    {:else}
        <div class="flex flex-col w-full max-w-md gap-3 px-6">
            <Label class="space-y-1">
                <span>IP address of your reMarkable tablet:</span>
                <Input
                    placeholder="10.11.99.1"
                    size="sm"
                    bind:value={rmIp}
                    color={isRmIpValid ? "base" : "red"}
                >
                    <TabletSolid slot="left" class="w-4 h-6" />
                </Input>
            </Label>
            <P size="xs" class="text-gray-500 dark:text-gray-400">
                Requires a USB cable and "USB web interface" enabled in Settings →
                Storage.
            </P>
        </div>
    {/if}

    <div class="flex flex-col items-center justify-between mt-6">
        <Button pill size="xl" on:click={onNext}>
            {#if !loading}
                <ArrowRightOutline class="w-5 h-5 me-2" /> Connect
            {:else}
                <Spinner />
            {/if}
        </Button>
    </div>
</main>
<Footer class="absolute bottom-0">
    <P size="sm"
        >Version {version}. Source available at <A onclick={onSourceClick}
            >{source}</A
        ></P
    >
</Footer>

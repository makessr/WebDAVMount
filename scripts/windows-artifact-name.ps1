function Get-WindowsArtifactBrand([string]$Version) {
    if ([version]$Version -ge [version]'0.72.8') { return 'MountBridge' }
    return 'WebDAVMount'
}

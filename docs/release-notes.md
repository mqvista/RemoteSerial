- 新增「USB 裝置」（Windows 與 Linux）：把遠端的整個 USB 裝置接到自己的電腦上，例如除錯器、加密狗、隨身碟；三個通道都可以用，授權方式與序列埠相同。Windows 分享時需要另外安裝 usbipd-win，程式會自動下載
- Mac 上可以在「設定」的「系統元件」解除安裝程式：登入後啟動、系統服務與虛擬裝置驅動程式一併移除，並可選擇刪除設定、登入狀態與記錄
- 遠端的序列埠拔掉後，清單中顯示「未接上」並變灰，不再顯示閒置；使用時才開啟的序列埠也一樣。被控端要更新到這一版
- Windows 解除安裝時，會詢問是否一併解除安裝虛擬裝置驅動程式

- New: USB devices (Windows and Linux). Attach a whole USB device of a remote computer to yours, such as a debug probe, a licence dongle or a USB drive; it works over all three channels and is authorized like a serial port. Sharing from Windows needs usbipd-win, which is downloaded for you
- On a Mac, the program can be uninstalled in Settings under System components, along with its login item, the system service and the virtual device driver; you can also delete the settings, sign-in state and logs
- When a remote serial port is unplugged, the list now shows it as not connected instead of idle, including ports that are opened only on use. The computer sharing the port has to be updated to this version
- Uninstalling on Windows now asks whether to uninstall the virtual device drivers too

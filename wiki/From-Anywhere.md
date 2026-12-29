**Settings → From anywhere → Reach it from anywhere** asks your router to open a port to EDX Drive, and shows the address to use. It closes the port when you switch it off or EDX Drive stops.

You need a password first. Use a long one, and turn on [two-step sign-in](Security): anyone on the internet can see the sign-in page.

## If it doesn't work

**"Your router didn't open the port."** Turn on **UPnP** (or NAT-PMP) in the router's settings. Or forward the port by hand: TCP 8443 to this computer.

**"Your provider shares one address between many homes."** This is called CGNAT. Many mobile and some fibre providers do it, and no program can get through it from inside. You can:

- ask the provider for a public IP address, which some give for free
- use a private network such as [Tailscale](https://tailscale.com/) or WireGuard. Turn "Reach it from anywhere" off and use the computer's Tailscale address.

**It works at home but not outside,** or the other way round: some routers can't reach their own outside address. At home, use the home address.

## A name instead of numbers

If you have a domain, or a free name from a dynamic DNS service, point it at your home and put it in **Your own address**.

With a certificate for that name, browsers stop warning. Get one from Let's Encrypt, for example with `certbot`, and give its files in **Use your own certificate**. Renewed files are picked up within a minute. EDX Drive doesn't fetch certificates itself.

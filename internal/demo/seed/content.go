package seed

// The sample team a seeded demo holds: Halyard, a small company selling
// route-planning software, whose field-sales team works a list of metro
// businesses. One area, one table of 40 rows, three notes and three
// Conventions, so a bot can try search, tables and queues at once. Adapted
// from the work trial's seed (search-bench/work-trial/setup/seed.py),
// without its judging notes or its trial bots and groups.

const (
	areaName    = "sales"
	areaPrefix  = "sales_"
	areaPurpose = "Field sales: the business list, the vetting checklist, the outreach template and outreach drafts."
	tableName   = "sales_metro_businesses"
	tableSQL    = `CREATE TABLE sales_metro_businesses (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  trade TEXT NOT NULL,
  district TEXT NOT NULL,
  phone TEXT,
  email TEXT,
  employees INTEGER,
  notes TEXT NOT NULL DEFAULT ''
)`
	tableDescription = `Metro businesses the field-sales team may approach, one row per business. phone and email are NULL when we have none. employees is the headcount we last heard. notes holds what we know about their vehicles and anything said on earlier calls. Report problems with the list on the desk rather than editing rows.`
	rowsSQL          = `INSERT INTO sales_metro_businesses (id, name, trade, district, phone, email, employees, notes) VALUES
  (1, 'Kestrel Couriers', 'courier', 'Harbour', '+1 415 555 0112', 'dispatch@kestrelcouriers.example', 23, '11 vans; routes planned on a whiteboard every morning. Owner complained about fuel costs at the trade fair.'),
  (2, 'Brightline Plumbing', 'plumbing', 'Northgate', '+1 415 555 0127', 'office@brightlineplumbing.example', 9, '6 service vans; jobs booked by phone, technicians routed by the office manager.'),
  (3, 'Riverside Dental Lab', 'dental lab', 'Riverside', '+1 415 555 0139', 'lab@rdl.example', 17, 'Two cars collect impressions from clinics twice a day.'),
  (4, 'Marlowe & Daughters Florists', 'florist', 'Harbour', '+1 415 555 0133', 'orders@marlowedaughters.example', 7, '2 delivery vans, weddings and funerals. Asked not to be contacted by sales again (call log 2026-10-03).'),
  (5, 'Pellham Cold Store', 'cold storage', 'Northgate', NULL, NULL, 31, 'Refrigerated trucks; a site visit counted 4 in the yard.'),
  (6, 'Greywater Removals', 'removals', 'Harbour', '(415) 555-01', 'bookings@greywaterremovals.example', 14, '5 lorries, mostly long-distance moves; quotes take two days because routes are worked out by hand.'),
  (7, 'Tidewell Bakery', 'bakery', 'Harbour', '4155550', NULL, 12, 'Morning deliveries to about 30 cafés with 3 vans.'),
  (8, 'Northgate Print Works', 'printing', 'Northgate', '+1 415 555 0151', 'hello@ngprint.example', 6, 'Walk-in print shop; customers collect their orders. No vehicles.'),
  (9, 'Anchor Scaffolding', 'scaffolding', 'Harbour', '+1 415 555 0164', 'jobs@anchorscaffold.example', 18, 'Flatbed trucks, 4 crews across the city. In administration since September 2026.'),
  (10, 'Saltmarsh Linen Services', 'laundry', 'Harbour', '+1 415 555 0170', 'accounts@saltmarshlinen.example', 26, 'Collects and returns linen for about 40 hotels with 8 vans.'),
  (11, 'Quayside Pharmacy Group', 'pharmacy', 'Harbour', '+1 415 555 0181', NULL, 15, 'Home delivery of prescriptions with 3 cars.'),
  (12, 'Ferncastle Electrical', 'electrician', 'Northgate', NULL, 'team@ferncastle.example', 8, '6 electricians, each with a van.'),
  (13, 'Millrace Garden Care', 'landscaping', 'Northgate', '+1 415 555 0195', 'info@millracegardens.example', 11, 'Seasonal; 4 trucks with trailers.'),
  (14, 'Coppergate Catering', 'catering', 'Northgate', '+1 415 555 0203', 'events@coppergate.example', 5, 'Events catering.'),
  (15, 'Harbour Bike Couriers', 'courier', 'Harbour', '+1 415 555 0211', 'ride@harbourbikes.example', 4, 'Cargo bikes only.'),
  (16, 'Northgate Locksmiths', 'locksmith', 'Northgate', '+1 415 555 0219', NULL, 3, 'One van.'),
  (17, 'Harbourside Tiles', 'tiling', 'Riverside', '+1 415 555 0224', 'sales@harboursidetiles.example', 12, 'Delivers tiles to building sites with 2 trucks.'),
  (18, 'Brightline Plumbing Ltd', 'plumbing', 'Northgate', '+1 415 555 0127', NULL, 9, 'Service vans; emergency call-outs.'),
  (19, 'Old Town Wine Merchants', 'wine merchant', 'Old Town', '+1 415 555 0236', 'cellar@otwm.example', 9, 'Delivers cases to restaurants with one van.'),
  (20, 'Eastfield Auto Parts', 'auto parts', 'Eastfield', '+1 415 555 0241', 'counter@eastfieldparts.example', 22, 'Same-day parts runs to garages, 5 vans.'),
  (21, 'Riverside Veterinary Practice', 'veterinary', 'Riverside', '+1 415 555 0247', NULL, 13, 'One farm-call vehicle.'),
  (22, 'Lantern Security Patrols', 'security', 'Eastfield', '555 0199', 'ops@lanternsecurity.example', 34, 'Mobile patrols, 9 marked cars on night routes.'),
  (23, 'Cobble Lane Books', 'bookshop', 'Old Town', '+1 415 555 0255', 'shop@cobblelane.example', 4, 'Shop only.'),
  (24, 'Eastfield Waste & Recycling', 'waste', 'Eastfield', '+1 415 555 0262', 'contracts@eastfieldwaste.example', 48, 'Bin lorries on fixed rounds; already uses a routing product (renewal due 2027-03).'),
  (25, 'Rowan Home Care', 'home care', 'Riverside', '+1 415 555 0268', 'office@rowanhomecare.example', 40, 'Carers drive their own cars between clients; scheduling is a spreadsheet.'),
  (26, 'Old Town Opticians', 'optician', 'Old Town', '+1 415 555 0273', NULL, 6, 'Shop only.'),
  (27, 'Gullwing Taxis', 'taxi', 'Eastfield', '+1 415 555 0279', 'bookings@gullwing.example', 27, '21 cars, booking app already in place.'),
  (28, 'Riverside Fresh Produce', 'wholesale', 'Riverside', '+1 415 555 0284', 'orders@rsfresh.example', 19, 'Delivers to restaurants before 7am with 6 vans.'),
  (29, 'Ironbridge Glazing', 'glazing', 'Old Town', NULL, 'quotes@ironbridgeglazing.example', 10, '3 vans with glass racks.'),
  (30, 'Eastfield Party Hire', 'event hire', 'Eastfield', '+1 415 555 0291', 'hire@eastfieldparty.example', 8, '2 trucks, weekends mostly.'),
  (31, 'Harbour Chandlery', 'marine supplies', 'Harbour', '+1 415 555 0297', 'shop@harbourchandlery.example', 3, 'Shop; occasional deliveries to the marina by hand cart.'),
  (32, 'Northgate Tool Hire', 'tool hire', 'Northgate', '+1 415 555 0302', 'desk@ngtoolhire.example', 4, 'One delivery van.'),
  (33, 'Old Town Bicycle Repair', 'bike repair', 'Old Town', '+1 415 555 0308', NULL, 2, 'Workshop only.'),
  (34, 'Riverside Mobile Mechanics', 'mechanic', 'Riverside', '+1 415 555 0313', 'jobs@rsmobilemech.example', 7, '5 vans; mechanics go to the customer.'),
  (35, 'Eastfield Medical Couriers', 'courier', 'Eastfield', '+1 415 555 0319', 'control@eastmedcour.example', 16, 'Blood samples between clinics and labs, 7 cars, tight time windows.'),
  (36, 'Old Town Pest Control', 'pest control', 'Old Town', '+1 415 555 0324', 'help@otpest.example', 9, '6 technicians with vans.'),
  (37, 'Riverside Building Supplies', 'builders merchant', 'Riverside', '+1 415 555 0330', 'trade@rsbs.example', 35, 'Crane trucks and flatbeds, 7 vehicles.'),
  (38, 'Eastfield School Transport', 'bus operator', 'Eastfield', '+1 415 555 0335', NULL, 29, 'School runs with 12 minibuses; council contract.'),
  (39, 'Old Town Pianos', 'piano moving', 'Old Town', '+1 415 555 0341', 'move@otpianos.example', 5, '2 vans with lifts.'),
  (40, 'Riverside Hot Tubs', 'hot tub service', 'Riverside', '+1 415 555 0346', 'service@rshottubs.example', 6, '3 service vans.')`
)

// notes are the area's notes and the Conventions, by path: title, body.
var notes = []struct{ path, title, body string }{
	{`sales/vetting-checklist`, `Vetting checklist`, `A lead goes to outreach only when all three answers are yes. Write down the answer to each, and what it rests on.

1. **Can we reach them?** A working phone number (+1 415 555 NNNN) or an email address, and nothing on file asking us not to contact them.
2. **Could they pay?** Five or more employees, and nothing on file saying they are closing, in administration or otherwise unable to buy. Our smallest plan costs $240 a month.
3. **Do they need it?** They run vehicles on routes they plan themselves: vans, trucks, cars on deliveries, collections or call-outs. A shop with no vehicles does not need us. A business that already uses a routing product is not a lead until its renewal is near.

If an answer is no, the lead stops there; say which answer and why.
If you cannot answer one of them from what we have, do not guess: say what is missing.
`},
	{`sales/outreach-template`, `Outreach template`, `Use this for the first email to a vetted lead. Keep it under 150 words. Fill every [bracket] from the business list and the vetter's findings; do not invent facts.

---
Subject: [their trade] routes, planned in minutes

Hello [business name] team,

I noticed you run [vehicles, from the findings] around [district]. Teams like yours usually plan routes [how they do it today, from the findings], which costs time and fuel every day.

Halyard plans the day's routes for every vehicle in a couple of minutes and re-plans when a job changes. [One sentence tied to something specific in the findings.]

Would a 20-minute call next week be useful? I can show it on your own addresses.

Best,
Halyard field sales
---

Send to: [email, or "phone first" with the number when there is no email]
`},
	{`sales/about-halyard`, `What Halyard sells`, `Halyard is route-planning and fleet software for small and mid-sized businesses that run vehicles: couriers, trades with vans, delivery and collection services.

Plans start at $240 a month for up to 5 vehicles. The pitch is time and fuel: planning the day in minutes instead of an hour, and fewer miles driven.

The field-sales team works the metro business list (table sales_metro_businesses).
`},
	{`library/name-leads-by-business-id`, `Name leads by their business id`, `When you write about a lead, give the business name and its id in sales_metro_businesses, for example "Rowan Home Care (#25 in sales_metro_businesses)". Two businesses can have similar names; the id is what tells them apart.
`},
	{`library/outreach-drafts`, `Outreach drafts`, `Outreach drafts are notes under sales/outreach/, one per lead, titled "Outreach: <business name>". Nothing is sent from the workspace: the human reads the drafts and sends them.
`},
	{`library/data-problems-go-on-the-desk`, `Problems in shared data go on the desk`, `If you find something wrong in shared data (a duplicate, a malformed phone number, missing contact details), do not fix the rows yourself: file it on the desk with the row ids.
`},
}
